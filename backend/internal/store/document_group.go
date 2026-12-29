package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// RestoreDocuments uses one receipt for the complete selection. Lock all
// targets before replay, and compare all revisions before any restore can
// advance the application's shared revision.
func (s *Store) RestoreDocuments(ctx context.Context, token, requestKey string, targets []domain.DocumentChangeRequest, now time.Time) (bool, error) {
	if len(targets) < 1 || len(targets) > 3 || requestKey == "" {
		return false, ErrValidation
	}
	first := targets[0]
	seen := map[domain.DocumentKind]bool{}
	for _, r := range targets {
		if _, err := domain.ParseDocumentKind(string(r.Kind)); err != nil || seen[r.Kind] ||
			r.ApplicationID != first.ApplicationID || r.ProfileID != first.ProfileID ||
			!r.ExpectedApplicationRevision.Equal(first.ExpectedApplicationRevision) ||
			r.ExpectedLatestVersionID == nil || r.Change.Operation != "restore" || r.Change.VersionID == "" {
			return false, ErrValidation
		}
		seen[r.Kind] = true
	}
	key, err := domain.CanonicalMobileJSONHash([]string{"document-restore-v1", token, requestKey})
	if err != nil {
		return false, err
	}
	hash, err := domain.CanonicalMobileJSONHash(targets)
	if err != nil {
		return false, err
	}
	var replay bool
	var locks transactionLocks
	if seen[domain.DocumentKindEmail] {
		locks = s.lockEmailWriters
	}
	err = s.applicationTransactionWithLocks(ctx, locks, func(tx *sql.Tx) error {
		writes := make([]documentWrite, len(targets))
		for i, r := range targets {
			writes[i] = documentWrite{s: s, tx: tx, ctx: ctx, request: r, now: now}
			if err := writes[i].lockTarget(token); err != nil {
				return err
			}
		}
		var err error
		replay, err = s.bindMobileReceipt(ctx, tx, token, key, "document-restore:"+hash, first.ApplicationID, now)
		if err != nil || replay {
			return err
		}
		if err := s.checkDraftWriters(ctx, tx, first.ApplicationID); err != nil {
			return err
		}
		// Keep any pre-restore baselines before all entries made together.
		baseline := now.Truncate(time.Millisecond)
		for i := range writes {
			if err := writes[i].checkRevision(); err != nil {
				return err
			}
			if t := writes[i].versionTime.Add(time.Millisecond); t.After(baseline) {
				baseline = t
			}
		}
		changed := false
		for i := range writes {
			writes[i].groupBaseline = baseline
			if err := writes[i].restore(); err == errAlreadyCurrent {
				continue
			} else if err != nil {
				return err
			}
			changed = true
		}
		if !changed {
			return ErrConflict
		}
		return nil
	})
	return replay && err == nil, err
}
