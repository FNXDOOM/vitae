package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// StopProfileTranslation stores a pre-provider or uncertain outcome without
// assuming which provider/database work completed. Committed success is not
// overwritten by stale stop handling.
func (s *Store) StopProfileTranslation(ctx context.Context, id string, now time.Time) (bool, error) {
	stopped := false
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var phase string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT phase FROM "GoProfileTranslation" WHERE id=?`), id).Scan(&phase)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if phase == "SUCCEEDED" || phase == "UNKNOWN" || phase == "FAILED_PRE_PROVIDER" {
			return nil
		}
		if err != nil {
			return err
		}
		target := "UNKNOWN"
		if phase == "QUEUED" || phase == "PREPARING" {
			target = "FAILED_PRE_PROVIDER"
		}
		if phase != "QUEUED" && phase != "PREPARING" && phase != "PROVIDER_STARTED" && phase != "COMMITTED" {
			return nil
		}
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "GoProfileTranslation" SET phase=?,source='{}',"updatedAt"=?,"finishedAt"=? WHERE id=? AND phase=?`), target, timestampArg(s.dialect, now), timestampArg(s.dialect, now), id, phase)); err != nil {
			return err
		}
		stopped = true
		return nil
	})
	return stopped, err
}

// RecoverProfileTranslations classifies an old prepared or in-flight attempt.
// A still-queued attempt may be claimed by the new worker. Other jobs are
// untouched because they live outside this task type.
func (s *Store) RecoverProfileTranslations(ctx context.Context, now time.Time) error {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM "GoProfileTranslation" WHERE phase IN ('PREPARING','PROVIDER_STARTED','COMMITTED')`)
	if err != nil {
		return err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := s.StopProfileTranslation(ctx, id, now); err != nil {
			return err
		}
	}
	return nil
}

// The id/profile resource, rather than its text, identifies prior completion.
func (s *Store) ProfileTranslationReplayScope(ctx context.Context, tokenID, sourceID, copyID string, now time.Time) (string, error) {
	return s.translationStatus(ctx, tokenID, sourceID, copyID, now, false)
}
