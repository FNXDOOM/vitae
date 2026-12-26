package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// CreateTrackedApplication creates an application and deduplicates retries by
// token, operation, request payload and idempotency key. A requested non-draft
// status is reached through the same first-send transition as the web app.
func (s *Store) CreateTrackedApplication(
	ctx context.Context,
	input domain.TrackedApplication,
	now time.Time,
) (domain.Application, bool, error) {
	if input.Status <= domain.StatusUnknown || input.Status > domain.StatusDeclined {
		return domain.Application{}, false, fmt.Errorf("%w: invalid status", ErrValidation)
	}
	if input.TokenID == "" || input.IdempotencyKey == "" {
		return domain.Application{}, false, fmt.Errorf("%w: token and idempotency key are required", ErrValidation)
	}
	fingerprintInput := input
	fingerprintInput.TokenID = ""
	fingerprintInput.IdempotencyKey = ""
	payload, err := json.Marshal(fingerprintInput)
	if err != nil {
		return domain.Application{}, false, fmt.Errorf("encode request fingerprint: %w", err)
	}
	operationName := "create-tracked-application"
	operation := operationName + ":" + auth.HashToken(string(payload))
	key := auth.HashToken(input.TokenID + "\n" + operationName + "\n" + input.IdempotencyKey)
	var created domain.Application
	replayed := false
	err = s.inApplicationTransaction(ctx, func(transaction *sql.Tx) error {
		replayed = false
		if input.PositionID != "" || input.LinkRevision != "" {
			if err := s.requireProfileWriter(ctx, transaction, input.TokenID, input.ProfileID, now); err != nil {
				return err
			}
		}
		if s.dialect == DialectPostgres {
			if _, err := transaction.ExecContext(ctx, s.rebind("SELECT pg_advisory_xact_lock(hashtext(?))"), key); err != nil {
				return fmt.Errorf("lock idempotency key: %w", err)
			}
		}
		var existingOperation string
		var resourceID string
		err := transaction.QueryRowContext(
			ctx,
			s.rebind("SELECT \"operation\", \"resourceId\" FROM \"MobileRequest\" WHERE \"key\" = ?"),
			key,
		).Scan(&existingOperation, &resourceID)
		if err == nil {
			if existingOperation != operation {
				return ErrConflict
			}
			created, err = s.queryApplication(ctx, transaction, resourceID, input.ProfileID, false)
			replayed = true
			return err
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("read idempotency key: %w", err)
		}

		profileID := input.ProfileID
		if profileID == "" {
			profileID, err = s.firstProfileID(ctx, transaction, now)
			if err != nil {
				return err
			}
		} else {
			if err := transaction.QueryRowContext(
				ctx,
				s.rebind("SELECT \"id\" FROM \"Profile\" WHERE \"id\" = ?"),
				profileID,
			).Scan(&profileID); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return fmt.Errorf("%w: unknown profileId", ErrValidation)
				}
				return fmt.Errorf("check profile: %w", err)
			}
		}
		applicationID, err := randomid.New("app_")
		if err != nil {
			return err
		}
		if input.PositionID != "" {
			if err := s.positionDraft(ctx, transaction, &input); err != nil {
				return err
			}
		}
		// Validate before insertion: the new application's URL can itself
		// change the applied filter in the posting projection.
		var linked *workspace
		if input.LinkRevision != "" {
			area, id := "postings", input.PostingID
			if input.StartupID != "" {
				area, id = "startups", input.StartupID
			}
			linked = &workspace{Store: s, WorkspaceScope: domain.WorkspaceScope{Profile: profileID, Area: area}, ctx: ctx, tx: transaction, now: now}
			if err := linked.load(); err != nil {
				return err
			}
			if input.LinkRevision != linked.view["revision"] || findRow(linked.items, id)["linkable"] != true {
				return ErrConflict
			}
		}
		title := trackedTitle(input.Role, input.Company)
		insert := "INSERT INTO \"Application\" (" +
			"\"id\", \"profileId\", \"origin\", \"title\", \"company\", \"role\", \"location\", \"mode\", " +
			"\"salary\", \"postingUrl\", \"postingText\", \"deadline\", \"status\", \"tone\", \"language\", " +
			"\"awaitingReview\", \"createdAt\", \"updatedAt\"" +
			") VALUES (?, ?, 'MANUAL', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'WARM', '', ?, ?, ?)"
		if _, err := transaction.ExecContext(
			ctx,
			s.rebind(insert),
			applicationID,
			profileID,
			title,
			input.Company,
			input.Role,
			input.Location,
			input.Mode,
			input.Salary,
			input.PostingURL,
			input.Posting,
			nullTimestampArg(s.dialect, input.Deadline),
			domain.StatusDraft.String(),
			false,
			timestampArg(s.dialect, now),
			timestampArg(s.dialect, now),
		); err != nil {
			return fmt.Errorf("create application: %w", err)
		}
		if input.PositionID != "" {
			rev, err := time.Parse(time.RFC3339Nano, input.PositionRevision)
			if err != nil {
				return ErrConflict
			}
			if err = s.markPosition(ctx, transaction, input.PositionID, rev, now, applicationID, false); err != nil {
				return err
			}
		}
		if linked != nil {
			// Never take over a link. A stale selection rolls back the new
			// application, its note, history and receipt as one transaction.
			query := `UPDATE "Posting" SET "applicationId"=?,"updatedAt"=?,"archivedAt"=NULL WHERE id=? AND "applicationId" IS NULL`
			args := []any{applicationID, timestampArg(s.dialect, now), input.PostingID}
			if linked.Area == "startups" {
				query = `UPDATE "Startup" SET "applicationId"=?,"updatedAt"=? WHERE id=? AND "applicationId" IS NULL AND ("profileId" IS NULL OR "profileId"=?)`
				args[2] = input.StartupID
				args = append(args, profileID)
			}
			if err := linked.one(query, args...); err != nil {
				return err
			}
		}
		if note := strings.TrimSpace(input.Note); note != "" {
			noteID, err := randomid.New("note_")
			if err != nil {
				return err
			}
			if _, err := transaction.ExecContext(
				ctx,
				s.rebind("INSERT INTO \"Note\" ("+
					"\"id\", \"applicationId\", \"body\", \"createdAt\", \"updatedAt\""+
					") VALUES (?, ?, ?, ?, ?)"),
				noteID,
				applicationID,
				note,
				timestampArg(s.dialect, now),
				timestampArg(s.dialect, now),
			); err != nil {
				return fmt.Errorf("create application note: %w", err)
			}
		}
		// A concurrent winner may have committed while we waited for the
		// advisory lock. ON CONFLICT makes PostgreSQL report an invisible
		// winner as a serialization failure so the next snapshot sees it.
		binding, err := transaction.ExecContext(
			ctx,
			s.rebind("INSERT INTO \"MobileRequest\" ("+
				"\"key\", \"tokenId\", \"operation\", \"resourceId\", \"createdAt\""+
				") VALUES (?, ?, ?, ?, ?) ON CONFLICT (\"key\") DO NOTHING"),
			key,
			input.TokenID,
			operation,
			applicationID,
			timestampArg(s.dialect, now),
		)
		if err != nil {
			return fmt.Errorf("record idempotency key: %w", err)
		}
		if n, err := binding.RowsAffected(); err != nil {
			return fmt.Errorf("check idempotency key: %w", err)
		} else if n != 1 {
			return ErrConflict
		}
		created, err = s.queryApplication(ctx, transaction, applicationID, "", false)
		if err != nil {
			return err
		}
		// The web helper treats a missing sentOn as a draft, although the HTTP
		// contract rejects that combination for a requested non-draft status.
		if input.Status == domain.StatusDraft || input.SentOn == nil {
			return nil
		}
		sentAt := input.SentOn.UTC()
		transition := domain.StatusChangeInput{
			ApplicationID:     applicationID,
			ProfileID:         profileID,
			To:                domain.StatusSent,
			ExpectedUpdatedAt: created.UpdatedAt,
			Now:               sentAt,
		}
		created, err = s.changeApplicationStatusTx(ctx, transaction, transition, now, &sentAt)
		if err != nil {
			return err
		}
		if input.Status == domain.StatusSent {
			return nil
		}
		later := now.UTC()
		if !later.After(sentAt) {
			later = sentAt
		}
		transition = domain.StatusChangeInput{
			ApplicationID:     applicationID,
			ProfileID:         profileID,
			To:                input.Status,
			ExpectedUpdatedAt: created.UpdatedAt,
			Now:               later,
		}
		created, err = s.changeApplicationStatusTx(ctx, transaction, transition, now.UTC(), &later)
		return err
	})
	return created, replayed, err
}

func trackedTitle(role, company string) string {
	parts := make([]string, 0, 2)
	if strings.TrimSpace(role) != "" {
		parts = append(parts, strings.TrimSpace(role))
	}
	if strings.TrimSpace(company) != "" {
		parts = append(parts, strings.TrimSpace(company))
	}
	if len(parts) == 0 {
		return "Untitled application"
	}
	return strings.Join(parts, " · ")
}
