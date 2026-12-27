package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type checkedDocument struct {
	units    jsonColumn
	trimmed  jsonColumn
	sections jsonColumn
}

func lockDocumentSource(ctx context.Context, tx *sql.Tx, s *Store, execution DocumentExecution) error {
	if s.dialect != DialectPostgres {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `LOCK TABLE "Profile", "Fact" IN SHARE MODE NOWAIT`); err != nil {
		return err
	}
	if len(execution.Frozen) == 0 {
		if _, err := tx.ExecContext(ctx, `LOCK TABLE "ProfileField", "Skill", "Language", "Experience", "ExperienceSkill",
			"Project", "ProjectSkill", "Education", "Certification", "Publication", "Reference",
			"CustomSection", "CustomItem" IN SHARE MODE NOWAIT`); err != nil {
			return err
		}
	}
	return nil
}

// checkDocumentSource is used immediately before any provider work and again
// before saving. It enforces the same invariants through one fence.
func checkDocumentSource(ctx context.Context, tx *sql.Tx, s *Store, execution DocumentExecution) (bool, checkedDocument, error) {
	var current checkedDocument
	expected, err := domain.ParseDocumentRevision(execution.ExpectedRevision)
	if err != nil {
		return true, current, nil
	}
	var appUpdated timestamp
	var profile sql.NullString
	var sections jsonColumn
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT "updatedAt","profileId",sections FROM "Application" WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`),
		execution.Scope.ApplicationID, execution.Scope.ProfileID).Scan(&appUpdated, &profile, &sections)
	if errors.Is(err, sql.ErrNoRows) {
		return true, current, nil
	}
	if err != nil {
		return false, current, err
	}
	if appUpdated.Time.UTC().Truncate(time.Millisecond).UnixMilli() != expected.UnixMilli() || !profile.Valid || profile.String != execution.Scope.ProfileID {
		return true, current, nil
	}
	current.sections.Raw = append(current.sections.Raw[:0], sections.Raw...)
	current.sections.Valid = sections.Valid
	var id string
	var units, trimmed jsonColumn
	var revision nullTimestamp
	docErr := tx.QueryRowContext(ctx, s.rebind(`SELECT id,units,trimmed,"updatedAt" FROM "Document" WHERE "applicationId"=? AND kind=?`),
		execution.Scope.ApplicationID, string(execution.Scope.Kind)).Scan(&id, &units, &trimmed, &revision)
	if execution.Operation == DocumentGenerate {
		if docErr == nil {
			return true, current, nil
		}
		if !errors.Is(docErr, sql.ErrNoRows) {
			return false, current, docErr
		}
		if execution.Original != nil {
			return true, current, nil
		}
		return false, current, nil
	}
	if errors.Is(docErr, sql.ErrNoRows) {
		return true, current, nil
	}
	if docErr != nil {
		return false, current, docErr
	}
	if execution.Original == nil || execution.Original.ID != id {
		return true, current, nil
	}
	originalRevision, parseErr := domain.ParseDocumentRevision(execution.Original.Revision)
	if parseErr != nil || !revision.Valid || revision.Time.UTC().Truncate(time.Millisecond).UnixMilli() != originalRevision.UnixMilli() {
		return true, current, nil
	}
	current.units, current.trimmed = units, trimmed
	current.units.Valid, current.trimmed.Valid = units.Valid, trimmed.Valid
	return false, current, nil
}

func (s *Store) verifyDocumentInputs(ctx context.Context, tx *sql.Tx, execution DocumentExecution) error {
	if err := lockDocumentSource(ctx, tx, s, execution); err != nil {
		return err
	}
	profile, err := s.documentProfileTx(ctx, tx, execution)
	if err != nil {
		return err
	}
	if profile.Fingerprint != execution.SourceFingerprint {
		return fmt.Errorf("%w: effective document inputs changed", ErrConflict)
	}
	return nil
}

func (s *Store) CheckDocumentSource(ctx context.Context, execution DocumentExecution) (bool, error) {
	changed := false
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		changed, _, err = checkDocumentSource(ctx, tx, s, execution)
		return err
	})
	return changed, err
}

func (s *Store) ReserveDocumentProvider(ctx context.Context, execution DocumentExecution, now time.Time) error {
	var changed bool
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		changed, _, err = checkDocumentSource(ctx, tx, s, execution)
		if err != nil {
			return err
		}
		if changed {
			return fmt.Errorf("document revision changed: %w", ErrConflict)
		}
		if err := s.verifyDocumentInputs(ctx, tx, execution); err != nil {
			return err
		}
		return s.reserveGoProviderTx(ctx, tx, execution.Scope.JobID, execution.AttemptRevision, now)
	})
	if changed {
		return ErrConflict
	}
	return err
}
