package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// QueuedMobileScoreIDs includes only newly issued and explicitly registered
// native scores in both the original Job and MobileRequest states.
func (s *Store) QueuedMobileScoreIDs(ctx context.Context, limit int) ([]string, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrValidation
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT j.id FROM "GoJobExecution" g
		JOIN "Job" j ON j.id=g."jobId"
		WHERE j.type='mobile-position-score' AND j.status='QUEUED'
		AND EXISTS (SELECT 1 FROM "MobileRequest" m WHERE m."resourceId"=j.id AND m.operation='score:queued')
		ORDER BY j."createdAt",j.id LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	return stringsFromRows(rows)
}

func stringsFromRows(rows *sql.Rows) ([]string, error) {
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var value string
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, rows.Err()
}

func parseMobileScoreInput(raw []byte) (MobileScoreInput, error) {
	var input MobileScoreInput
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || !json.Valid(raw) || !validStoredID(input.PositionID, 100) || !validStoredID(input.ProfileID, 100) ||
		!validStoredID(input.TokenID, 100) || input.Revision == "" || len(input.Snapshot) != 64 || input.Scorer != "AI" {
		return input, fmt.Errorf("%w: mobile score input", ErrLegacyExecution)
	}
	return input, nil
}

// ClaimMobileScore inspects structured input and claims its original slot and
// Go-issued job once. Provider preparation cannot repeat an old runner's work.
func (s *Store) ClaimMobileScore(ctx context.Context, jobID string, now time.Time) (MobileScoreExecution, bool, error) {
	var out MobileScoreExecution
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		out = MobileScoreExecution{}
		var raw jsonColumn
		var status string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT j.input,j.status FROM "GoJobExecution" g JOIN "Job" j ON j.id=g."jobId" WHERE g."jobId"=? AND j.type=?`), jobID, LegacyScoreJobType).Scan(&raw, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if status != "QUEUED" {
			return nil
		}
		input, err := parseMobileScoreInput(raw.Raw)
		if err != nil {
			return err
		}
		slot, err := domain.PositionScoreSlot(input.ProfileID, input.PositionID)
		if err != nil {
			return err
		}
		now = now.UTC().Truncate(time.Millisecond)
		_, fingerprint, err := s.scoreSourceTx(ctx, tx, MobileScoreCommand{TokenID: input.TokenID, PositionID: input.PositionID, ProfileID: input.ProfileID, Revision: input.Revision})
		if err != nil {
			return err
		}
		if fingerprint != input.Snapshot {
			return ErrConflict
		}
		affected, updateErr := tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRequest" SET operation='score:started' WHERE "key"=? AND operation='score:queued' AND "resourceId"=? AND "tokenId"=?`), slot, jobID, input.TokenID)
		if updateErr != nil {
			return updateErr
		}
		if n, err := affected.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrConflict
		}
		accepted, updateErr := tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='RUNNING',step='Preparing score',"startedAt"=?,"updatedAt"=? WHERE id=? AND status='QUEUED'`), timestampArg(s.dialect, now), timestampArg(s.dialect, now), jobID)
		if updateErr != nil {
			return updateErr
		}
		if n, err := accepted.RowsAffected(); err != nil {
			return err
		} else if n != 1 {
			return ErrConflict
		}
		out = MobileScoreExecution{JobID: jobID, Scope: MobileScoreCommand{TokenID: input.TokenID, PositionID: input.PositionID, ProfileID: input.ProfileID, Revision: input.Revision}, Slot: slot, Snapshot: input.Snapshot, Scorer: input.Scorer, StartedAt: now}
		return nil
	})
	return out, err == nil && out.Scope.TokenID != "", err
}

// A permanently invalid queued request must not starve every other queue.
// A concurrent successful claim always wins. Never reset a started slot.
func (s *Store) RejectQueuedScore(ctx context.Context, job string, now time.Time) error {
	return s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='FAILED',step=NULL,
			error='Scoring input changed before dispatch.',"finishedAt"=?,"updatedAt"=?
			WHERE id=? AND type=? AND status='QUEUED' AND EXISTS
			(SELECT 1 FROM "GoJobExecution" WHERE "jobId"=?)`),
			timestampArg(s.dialect, now), timestampArg(s.dialect, now), job, LegacyScoreJobType, job)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n == 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM "MobileRequest" WHERE "resourceId"=? AND operation='score:queued'`), job)
		return err
	})
}

func (s *Store) compareMobileScoreInputs(ctx context.Context, tx *sql.Tx, execution MobileScoreExecution) (ScoreSource, error) {
	statement := `SELECT j.input FROM "Job" j
		JOIN "MobileRequest" r ON r."resourceId"=j.id AND r."tokenId"=? AND r.operation LIKE 'position-score:%'
		WHERE j.id=? AND j.type='mobile-position-score' AND j.status='RUNNING' AND j.key=?`
	if s.dialect == DialectPostgres {
		statement += ` FOR SHARE`
	}
	var raw jsonColumn
	if err := tx.QueryRowContext(ctx, s.rebind(statement), execution.Scope.TokenID, execution.JobID, "mobile-position-score:"+execution.Slot).Scan(&raw); err != nil {
		return ScoreSource{}, notFoundOrWrap("score command", err)
	}
	input, err := parseMobileScoreInput(raw.Raw)
	if err != nil || input.PositionID != execution.Scope.PositionID || input.ProfileID != execution.Scope.ProfileID ||
		input.TokenID != execution.Scope.TokenID || input.Revision != execution.Scope.Revision ||
		input.Snapshot != execution.Snapshot || input.Scorer != execution.Scorer {
		return ScoreSource{}, ErrConflict
	}
	source, fingerprint, err := s.scoreSourceTx(ctx, tx, execution.Scope)
	if err != nil {
		return ScoreSource{}, err
	}
	if fingerprint != execution.Snapshot {
		return ScoreSource{}, ErrConflict
	}
	return source, nil
}

// ReserveMobileScore changes the original queued operation to started after
// all input guards and before local model discovery or any provider request.
func (s *Store) ReserveMobileScore(ctx context.Context, execution *MobileScoreExecution) error {
	if execution == nil || execution.ProviderStarted {
		return ErrConflict
	}
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := s.compareMobileScoreInputs(ctx, tx, *execution); err != nil {
			return err
		}
		return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET step='Scoring it against your profile',"updatedAt"=?
			WHERE id=? AND type=? AND status='RUNNING' AND "startedAt"=? AND step='Preparing score'
			AND EXISTS (SELECT 1 FROM "GoJobExecution" WHERE "jobId"=?)
			AND EXISTS (SELECT 1 FROM "MobileRequest" WHERE "key"=? AND "resourceId"=? AND "tokenId"=? AND operation='score:started')`),
			timestampArg(s.dialect, time.Now().UTC()), execution.JobID, LegacyScoreJobType, timestampArg(s.dialect, execution.StartedAt),
			execution.JobID, execution.Slot, execution.JobID, execution.Scope.TokenID))
	})
	execution.ProviderStarted = err == nil
	return err
}

// PrepareMobileScore returns the reviewed prompt source before the provider
// boundary. The caller must reserve it in its generator before construction.
func (s *Store) MobileScoreSource(ctx context.Context, execution MobileScoreExecution) (ScoreSource, error) {
	var out ScoreSource
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = s.compareMobileScoreInputs(ctx, tx, execution)
		return err
	})
	return out, err
}

func (s *Store) CompleteMobileScore(ctx context.Context, execution MobileScoreExecution, answer ScoreAnswer, now time.Time) error {
	if !execution.ProviderStarted || answer.Fit.Score < 0 || answer.Fit.Score > 100 || answer.ScoredWith == "" {
		return ErrValidation
	}
	return s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if s.dialect == DialectPostgres {
			if _, err := tx.ExecContext(ctx, `LOCK TABLE "PostingScore" IN SHARE ROW EXCLUSIVE MODE NOWAIT`); err != nil {
				return err
			}
		}
		current, err := s.compareMobileScoreInputs(ctx, tx, execution)
		if err != nil {
			return err
		}
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRequest" SET operation='score:done' WHERE "key"=? AND operation='score:started' AND "resourceId"=? AND "tokenId"=?`), execution.Slot, execution.JobID, execution.Scope.TokenID)); err != nil {
			return err
		}
		fit := answer.Fit
		reasons, err := json.Marshal(fit.Reasons)
		if err != nil {
			return err
		}
		redFlags, err := json.Marshal(fit.RedFlags)
		if err != nil {
			return err
		}
		breakdown, err := json.Marshal(fit.Breakdown)
		if err != nil {
			return err
		}
		result := time.Now().UTC()
		if !now.IsZero() {
			result = now
		}
		j := s.jsonPlaceholder()
		stmt := `INSERT INTO "PostingScore" (source,"externalId","profileId",score,reasons,"redFlags",breakdown,"scoredWith","createdAt","updatedAt") VALUES (?,?,?,?,` + j + `,` + j + `,` + j + `,?,?,?)
			ON CONFLICT(source,"externalId","profileId") DO UPDATE SET score=excluded.score,reasons=excluded.reasons,"redFlags"=excluded."redFlags",breakdown=excluded.breakdown,"scoredWith"=excluded."scoredWith","updatedAt"=?`
		if err := oneRow(tx.ExecContext(ctx, s.rebind(stmt), current.Posting.Source, current.Posting.ExternalID, execution.Scope.ProfileID, fit.Score, string(reasons), string(redFlags), string(breakdown), answer.ScoredWith, timestampArg(s.dialect, result), timestampArg(s.dialect, result), timestampArg(s.dialect, result))); err != nil {
			return err
		}
		resultJSON, err := json.Marshal(struct {
			Score int `json:"score"`
		}{fit.Score})
		if err != nil {
			return err
		}
		query := `UPDATE "Job" SET status='DONE',step=NULL,result=` + s.jsonPlaceholder() + `,"finishedAt"=?,"updatedAt"=? WHERE id=? AND type=? AND status='RUNNING' AND "startedAt"=? AND step='Scoring it against your profile' AND EXISTS (SELECT 1 FROM "GoJobExecution" g WHERE g."jobId"="Job".id)`
		return oneRow(tx.ExecContext(ctx, s.rebind(query), string(resultJSON), timestampArg(s.dialect, result), timestampArg(s.dialect, result), execution.JobID, LegacyScoreJobType, timestampArg(s.dialect, execution.StartedAt)))
	})
}

// StopMobileScore preserves its started or queued slot for lookup as UNKNOWN.
// The job error is safe and the ownership registry is still mandatory.
func (s *Store) StopMobileScore(ctx context.Context, jobID string, now time.Time) (bool, error) {
	var count int64
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='FAILED',step=NULL,error=?,"finishedAt"=?,"updatedAt"=?
			WHERE id=? AND type=? AND status IN ('QUEUED','RUNNING') AND EXISTS (SELECT 1 FROM "GoJobExecution" WHERE "jobId"=?)`),
			"Scoring outcome is not confirmed.", timestampArg(s.dialect, now), timestampArg(s.dialect, now), jobID, LegacyScoreJobType, jobID)
		if err != nil {
			return err
		}
		count, _ = res.RowsAffected()
		return nil
	})
	return count == 1, err
}

// RecoverMobileScores handles only new native in-process RUNNING work. Old
// legacy jobs and queued owned work are intentionally not silently adopted.
func (s *Store) RecoverMobileScores(ctx context.Context, now time.Time) error {
	rows, err := s.db.QueryContext(ctx, `SELECT j.id FROM "GoJobExecution" g JOIN "Job" j ON j.id=g."jobId" WHERE j.type='mobile-position-score' AND j.status='RUNNING'`)
	if err != nil {
		return err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.StopMobileScore(ctx, id, now); err != nil {
			return err
		}
	}
	return nil
}
