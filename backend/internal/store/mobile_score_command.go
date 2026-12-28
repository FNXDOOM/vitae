package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

func scoreRequestKey(token, key string) (string, error) {
	return domain.CanonicalMobileJSONHash([]string{"score-request", token, key})
}

func scoreOperation(command MobileScoreCommand) (string, error) {
	revision, err := time.Parse(time.RFC3339Nano, command.Revision)
	if err != nil {
		return "", ErrValidation
	}
	// The signed bridge marshals the UTC time without trailing fractional
	// zeros. The token belongs to the request key, outside the command body.
	operation, err := domain.CanonicalMobileJSONHash(struct {
		PositionID     string `json:"positionId"`
		ProfileID      string `json:"profileId"`
		Operation      string `json:"operation"`
		Revision       string `json:"revision"`
		IdempotencyKey string `json:"idempotencyKey"`
	}{command.PositionID, command.ProfileID, "score", revision.UTC().Format(time.RFC3339Nano), command.RequestKey})
	return "position-score:" + operation, err
}

// Preserve receipts from the first standalone Go implementation.
func priorScoreOperation(command MobileScoreCommand) (string, error) {
	operation, err := scoreHash(struct {
		PositionID     string `json:"positionId"`
		ProfileID      string `json:"profileId"`
		TokenID        string `json:"tokenId"`
		Operation      string `json:"operation"`
		Revision       string `json:"revision"`
		IdempotencyKey string `json:"idempotencyKey"`
	}{command.PositionID, command.ProfileID, command.TokenID, "score", command.Revision, command.RequestKey})
	return "position-score:" + operation, err
}

func validMobileScoreKey(key string) bool {
	if len(key) < 16 || len(key) > 128 {
		return false
	}
	for _, r := range key {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

func (s *Store) scoreResponse(ctx context.Context, tx *sql.Tx, jobID string) (ScoreResult, error) {
	var status, kind string
	var raw jsonColumn
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT type,status,result FROM "Job" WHERE id=?`), jobID).Scan(&kind, &status, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return ScoreResult{Status: "UNKNOWN"}, nil
	}
	if err != nil {
		return ScoreResult{}, err
	}
	if kind != LegacyScoreJobType {
		return ScoreResult{Status: "UNKNOWN"}, nil
	}
	if status == "DONE" {
		if score, ok := jobResultInt(raw.Raw, "score"); ok && score >= 0 && score <= 100 {
			return ScoreResult{Status: "DONE", Score: &score}, nil
		}
	}
	if status == "QUEUED" || status == "RUNNING" {
		return ScoreResult{Status: status}, nil
	}
	return ScoreResult{Status: "UNKNOWN"}, nil
}

// StartMobilePositionScore creates a job and both request/slot rows
// atomically. Existing legacy scores remain inspectable but are not adopted by
// the Go worker; only new jobs receive its ownership marker.
func (s *Store) StartMobilePositionScore(ctx context.Context, command MobileScoreCommand, now time.Time) (ScoreResult, error) {
	if strings.HasPrefix(command.TokenID, "web_") {
		return ScoreResult{}, ErrUnauthorized
	}
	if !validStoredID(command.PositionID, 100) || !validStoredID(command.ProfileID, 100) ||
		!validStoredID(command.TokenID, 100) || !validMobileScoreKey(command.RequestKey) || command.Revision == "" {
		return ScoreResult{}, ErrValidation
	}
	if revision, err := time.Parse(time.RFC3339Nano, command.Revision); err != nil || revision.Nanosecond()%1e6 != 0 {
		return ScoreResult{}, ErrValidation
	} else {
		command.Revision = revision.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	}
	slot, err := domain.PositionScoreSlot(command.ProfileID, command.PositionID)
	if err != nil {
		return ScoreResult{}, err
	}
	key, err := scoreRequestKey(command.TokenID, command.RequestKey)
	if err != nil {
		return ScoreResult{}, err
	}
	operation, err := scoreOperation(command)
	if err != nil {
		return ScoreResult{}, err
	}
	var result ScoreResult
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireProfileWriter(ctx, tx, command.TokenID, command.ProfileID, now); err != nil {
			return err
		}
		var description string
		stmt := `SELECT description FROM "Posting" WHERE id=? AND complete=true AND ` + visiblePosition
		if s.dialect == DialectPostgres {
			stmt += ` FOR UPDATE`
		}
		if err := tx.QueryRowContext(ctx, s.rebind(stmt), command.PositionID).Scan(&description); err != nil {
			return notFoundOrWrap("score posting", err)
		}
		if documentTrim(description) == "" {
			return ErrNotFound
		}
		receipt, found, err := s.scoreReceipt(ctx, tx, key)
		if err != nil {
			return err
		}
		if !found {
			oldKey, hashErr := scoreHash([]string{"score-request", command.TokenID, command.RequestKey})
			if hashErr != nil {
				return hashErr
			}
			if oldKey != key {
				receipt, found, err = s.scoreReceipt(ctx, tx, oldKey)
				if err != nil {
					return err
				}
			}
		}
		if found {
			prior, hashErr := priorScoreOperation(command)
			if receipt.TokenID != command.TokenID || receipt.Operation != operation && (hashErr != nil || receipt.Operation != prior) {
				return ErrConflict
			}
			result, err = s.scoreResponse(ctx, tx, receipt.ResourceID)
			result.Replayed = err == nil
			return err
		}
		latest, found, err := s.scoreReceipt(ctx, tx, slot)
		if err != nil {
			return err
		}
		if found && latest.Operation != "score:done" {
			return ErrConflict
		}
		_, fingerprint, err := s.scoreSourceTx(ctx, tx, command)
		if err != nil {
			return err
		}
		jobID, err := randomid.New("score_")
		if err != nil {
			return err
		}
		input, err := json.Marshal(MobileScoreInput{PositionID: command.PositionID, ProfileID: command.ProfileID, TokenID: command.TokenID, Revision: command.Revision, Snapshot: fingerprint, Scorer: "AI"})
		if err != nil {
			return err
		}
		if found {
			if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM "MobileRequest" WHERE "key"=? AND operation='score:done'`), slot); err != nil {
				return err
			}
		}
		query := `INSERT INTO "Job" (id,type,key,status,input,"updatedAt") VALUES (?,?,?,'QUEUED',` + s.jsonPlaceholder() + `,?)`
		if err := checkProfileInsert(tx.ExecContext(ctx, s.rebind(query), jobID, LegacyScoreJobType, "mobile-position-score:"+slot, string(input), timestampArg(s.dialect, now))); err != nil {
			return err
		}
		if err := checkProfileInsert(tx.ExecContext(ctx, s.rebind(`INSERT INTO "GoJobExecution" ("jobId","createdAt") VALUES (?,?)`), jobID, timestampArg(s.dialect, now))); err != nil {
			return err
		}
		// Concurrent inserts invisible to a repeatable-read snapshot trigger a
		// serialization retry. A visible conflict rolls back both receipts.
		affected, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt") VALUES (?,?,?,?,?),(?,?,?,?,?) ON CONFLICT ("key") DO NOTHING`), key, command.TokenID, operation, jobID, timestampArg(s.dialect, now), slot, command.TokenID, "score:queued", jobID, timestampArg(s.dialect, now))
		if err != nil {
			return err
		}
		if n, err := affected.RowsAffected(); err != nil || n != 2 {
			return ErrConflict
		}
		result = ScoreResult{Status: "QUEUED"}
		return nil
	})
	return result, err
}

type scoreReceipt struct{ TokenID, Operation, ResourceID string }

func (s *Store) scoreReceipt(ctx context.Context, tx *sql.Tx, key string) (scoreReceipt, bool, error) {
	var row scoreReceipt
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT "tokenId",operation,"resourceId" FROM "MobileRequest" WHERE "key"=?`), key).Scan(&row.TokenID, &row.Operation, &row.ResourceID)
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	if err != nil {
		return row, false, err
	}
	return row, true, nil
}
