package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// ChangeApplicationStatus applies a revision-checked transition, freezes the
// application on its first send, and writes its history event atomically.
func (s *Store) ChangeApplicationStatus(
	ctx context.Context,
	input domain.StatusChangeInput,
) (domain.Application, error) {
	if input.ExpectedUpdatedAt.IsZero() || input.Now.IsZero() {
		return domain.Application{}, fmt.Errorf("%w: revision and time are required", ErrValidation)
	}
	if input.To <= domain.StatusUnknown || input.To > domain.StatusDeclined {
		return domain.Application{}, fmt.Errorf("%w: invalid status", ErrValidation)
	}
	if !domain.ValidSentVia(input.SentVia) {
		return domain.Application{}, fmt.Errorf("%w: invalid sentVia", ErrValidation)
	}
	var updated domain.Application
	err := s.inApplicationTransaction(ctx, func(transaction *sql.Tx) error {
		if s.dialect == DialectPostgres {
			if _, err := transaction.ExecContext(
				ctx,
				s.rebind("SELECT pg_advisory_xact_lock(hashtext(?))"),
				input.ApplicationID,
			); err != nil {
				return fmt.Errorf("lock application: %w", err)
			}
		}
		var err error
		updated, err = s.changeApplicationStatusTx(ctx, transaction, input, input.Now, nil)
		return err
	})
	return updated, err
}

// changeApplicationStatusTx runs inside the caller's transaction. revisionNow
// drives the monotonic write revision; eventAt overrides only the occurrence
// time recorded in StatusEvent for backfilled tracked applications.
func (s *Store) changeApplicationStatusTx(
	ctx context.Context,
	transaction *sql.Tx,
	input domain.StatusChangeInput,
	revisionNow time.Time,
	eventAt *time.Time,
) (domain.Application, error) {
	application, err := s.queryApplication(ctx, transaction, input.ApplicationID, "", true)
	if err != nil {
		return domain.Application{}, err
	}
	if application.ProfileID == nil || *application.ProfileID != input.ProfileID {
		return domain.Application{}, ErrNotFound
	}
	if !application.UpdatedAt.Equal(input.ExpectedUpdatedAt) {
		return domain.Application{}, ErrConflict
	}
	if revisionNow.IsZero() {
		return domain.Application{}, fmt.Errorf("%w: revision time is required", ErrValidation)
	}
	fields := domain.StatusFields{
		Status:        application.Status,
		FurthestStage: application.FurthestStage,
		SentAt:        application.SentAt,
	}
	changeTime := revisionNow.Truncate(time.Millisecond)
	if !changeTime.After(application.UpdatedAt) {
		changeTime = application.UpdatedAt.Add(time.Millisecond)
	}
	occurredAt := revisionNow.UTC().Truncate(time.Millisecond)
	if eventAt != nil {
		occurredAt = eventAt.UTC().Truncate(time.Millisecond)
	}
	if occurredAt.IsZero() {
		return domain.Application{}, fmt.Errorf("%w: event time is required", ErrValidation)
	}
	change := domain.Advance(fields, input.To, occurredAt)
	if change == nil {
		return application, nil
	}
	firstSend := application.SentAt == nil && change.Fields.SentAt != nil
	var frozenJSON []byte
	var sectionsJSON []byte
	if firstSend {
		frozenJSON, sectionsJSON, err = s.frozenDataForSendTx(ctx, transaction, input.ApplicationID, revisionNow)
		if err != nil {
			return domain.Application{}, fmt.Errorf("freeze first send: %w", err)
		}
	}

	update := "UPDATE \"Application\" SET " +
		"\"status\" = ?, \"furthestStage\" = ?, \"sentAt\" = ?, " +
		"\"boardSort\" = NULL, \"updatedAt\" = ?"
	args := []any{
		change.Fields.Status.String(),
		stageArg(change.Fields.FurthestStage),
		nullTimestampArg(s.dialect, change.Fields.SentAt),
		timestampArg(s.dialect, changeTime),
	}
	if firstSend {
		update += ", \"frozen\" = " + s.jsonPlaceholder() + ", \"sections\" = " + s.jsonPlaceholder()
		args = append(args, string(frozenJSON), string(sectionsJSON))
		if input.SentVia != "" {
			update += ", \"sentVia\" = ?"
			args = append(args, input.SentVia)
		}
	}
	update += " WHERE \"id\" = ? AND \"updatedAt\" = ?"
	args = append(args, input.ApplicationID, timestampArg(s.dialect, input.ExpectedUpdatedAt))
	result, err := transaction.ExecContext(ctx, s.rebind(update), args...)
	if err != nil {
		return domain.Application{}, fmt.Errorf("update application status: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return domain.Application{}, fmt.Errorf("update application status rows: %w", err)
	}
	if rows != 1 {
		return domain.Application{}, ErrConflict
	}
	eventID, err := s.newStatusEventID(ctx, transaction, input.ApplicationID)
	if err != nil {
		return domain.Application{}, err
	}
	change.Event.ID = eventID
	change.Event.ApplicationID = input.ApplicationID
	change.Event.PreviousBoardSort = application.BoardSort
	if _, err := transaction.ExecContext(
		ctx,
		s.rebind("INSERT INTO \"StatusEvent\" ("+
			"\"id\", \"applicationId\", \"from\", \"to\", \"at\", \"previousFurthestStage\", "+
			"\"previousSentAt\", \"previousBoardSort\""+
			") VALUES (?, ?, ?, ?, ?, ?, ?, ?)"),
		change.Event.ID,
		change.Event.ApplicationID,
		change.Event.From.String(),
		change.Event.To.String(),
		timestampArg(s.dialect, change.Event.At),
		stageArg(change.Event.PreviousFurthestStage),
		nullTimestampArg(s.dialect, change.Event.PreviousSentAt),
		intArg(change.Event.PreviousBoardSort),
	); err != nil {
		return domain.Application{}, fmt.Errorf("record status event: %w", err)
	}
	application.Status = change.Fields.Status
	application.FurthestStage = change.Fields.FurthestStage
	application.SentAt = change.Fields.SentAt
	application.UpdatedAt = changeTime
	application.BoardSort = nil
	if firstSend && input.SentVia != "" {
		sentVia := input.SentVia
		application.SentVia = &sentVia
	}
	return application, nil
}

// Both writers hold the application lock. Undo pops the last position;
// a random suffix prevents an old undo link from targeting its replacement.
// Keep this format in sync with src/lib/status-changes.ts.
func (s *Store) newStatusEventID(ctx context.Context, tx *sql.Tx, applicationID string) (string, error) {
	var count int64
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT count(*) FROM "StatusEvent" WHERE "applicationId" = ?`), applicationID).Scan(&count); err != nil {
		return "", fmt.Errorf("count application events: %w", err)
	}
	return randomid.New(fmt.Sprintf("ev2_%012d_", count+1))
}

func intArg(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}
