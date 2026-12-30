package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type checkedDocument struct {
	scoring       ScoreSource
	message       MessageInputs
	interview     PreparationRound
	drafts        []setDraft
	documentsHash string
	appRevision   time.Time
	units         jsonColumn
	trimmed       jsonColumn
	sections      jsonColumn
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
	current.appRevision = appUpdated.Time
	current.sections.Raw = append(current.sections.Raw[:0], sections.Raw...)
	current.sections.Valid = sections.Valid
	if execution.Operation == CheckRequirements {
		var hash string
		current.scoring, hash, err = s.requirementSource(ctx, tx, execution.Scope)
		if errors.Is(err, ErrConflict) {
			return true, current, nil
		}
		return hash != execution.SourceFingerprint || execution.Scoring.Profile != nil && !reflect.DeepEqual(execution.Scoring, current.scoring), current, err
	}
	if execution.Operation == WriteMessage {
		current.message, err = s.messageInputs(ctx, tx, execution.Scope, &execution.Message.Command, execution.Reference)
		if errors.Is(err, ErrConflict) {
			return true, current, nil
		}
		return execution.Message.SourceHash != "" && execution.Message != current.message, current, err
	}
	if execution.Operation == PrepareInterview {
		current.interview, err = s.preparationRound(ctx, tx, execution.Scope, execution.Original)
		if errors.Is(err, ErrConflict) {
			return true, current, nil
		}
		return execution.Interview.Round != 0 && !reflect.DeepEqual(execution.Interview, current.interview), current, err
	}
	if execution.Operation == DocumentRefineSet {
		current.drafts, current.documentsHash, err = s.documentSetInputs(ctx, tx, execution.Scope, execution.Originals)
		if errors.Is(err, ErrConflict) {
			return true, current, nil
		}
		return err == nil && execution.drafts != nil && !reflect.DeepEqual(current.drafts, execution.drafts), current, err
	}
	if execution.Operation == DocumentAsk {
		return execution.Scope.Kind != QuestionScope || execution.Original != nil || execution.TargetUnitID != "", current, nil
	}
	if execution.Scope.Kind == domain.DocumentKindEmail {
		if !emailJob(execution.Scope.JobID) || !(s.emailRefinement && execution.Operation == DocumentRefine || s.emailWriting && execution.Operation == DocumentWriteEmail) {
			return true, current, nil
		}
		if err := s.checkEmailDraft(ctx, tx, execution.Scope); err != nil {
			if errors.Is(err, ErrConflict) {
				return true, current, nil
			}
			return false, current, err
		}
	}
	var id string
	var units, trimmed jsonColumn
	var revision nullTimestamp
	docErr := tx.QueryRowContext(ctx, s.rebind(`SELECT id,units,trimmed,"updatedAt" FROM "Document" WHERE "applicationId"=? AND kind=?`),
		execution.Scope.ApplicationID, string(execution.Scope.Kind)).Scan(&id, &units, &trimmed, &revision)
	if execution.Operation == DocumentGenerate || execution.Operation == DocumentWriteEmail && execution.Original == nil {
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
	parts := rewriteUnits(units.Raw)
	if execution.Original == nil || execution.Original.ID != id || parts == nil {
		return true, current, nil
	}
	if execution.Scope.Kind == domain.DocumentKindEmail {
		if !editableEmail(parts) || !validEmailTrimmed(trimmed) {
			return true, current, nil
		}
		if execution.OriginalUnits != nil {
			currentTo, _ := findUnit(parts, "to")
			claimedTo, found := findUnit(rewriteUnits(execution.OriginalUnits), "to")
			if !found || !reflect.DeepEqual(currentTo, claimedTo) {
				return true, current, nil
			}
		}
	}
	if execution.TargetUnitID != "" {
		if _, ok := refinementTarget(units.Raw, execution.TargetUnitID); !ok {
			return true, current, nil
		}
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
	scope := execution.Scope
	if !s.acceptsDocumentOwner(scope.TokenID) {
		return ErrUnauthorized
	}
	if err := s.requireWritableToken(ctx, tx, scope.TokenID, time.Now().UTC()); err != nil {
		return err
	}
	var message *MessageCommand
	if execution.Operation == WriteMessage {
		message = &execution.Message.Command
	}
	binding, err := (DocumentStartRequest{
		Message:   message,
		Operation: string(execution.Operation), Scope: scope,
		ExpectedRevision: execution.ExpectedRevision, Original: execution.Original, Originals: execution.Originals, Request: execution.Request, TargetUnitID: execution.TargetUnitID,
	}).operationHash()
	if err != nil {
		return err
	}
	statement := `SELECT j.input FROM "Job" j JOIN "GoJobExecution" g ON g."jobId"=j.id
		JOIN "MobileRequest" m ON m."resourceId"=j.id AND m."tokenId"=? AND m.operation=?
		WHERE j.id=? AND j."applicationId"=? AND j.status='RUNNING' AND j.type=?`
	if s.dialect == DialectPostgres {
		statement += ` FOR SHARE`
	}
	kind := "write-document"
	if execution.Operation == CheckRequirements {
		kind = "check-requirements"
	}
	if execution.Operation == WriteMessage {
		kind = "write-message"
	}
	if execution.Operation == PrepareInterview {
		kind = "prepare-interview"
	}
	if execution.Operation == DocumentWriteEmail {
		kind = "write-email"
	}
	if execution.Operation == DocumentRefine || execution.Operation == DocumentAsk || execution.Operation == DocumentRefineSet {
		kind = "refine"
	}
	var input jsonColumn
	if err := tx.QueryRowContext(ctx, s.rebind(statement), scope.TokenID, binding, scope.JobID, scope.ApplicationID, kind).Scan(&input); err != nil {
		return notFoundOrWrap("document execution", err)
	}
	if !matchesDocumentJob(input.Raw, scope) {
		return ErrConflict
	}
	var saved documentJobInput
	if json.Unmarshal(input.Raw, &saved) != nil || saved.WebBinding != s.webDocumentBinding(scope.TokenID, scope.JobID) || saved.ApplicationID != scope.ApplicationID || saved.Source.ProfileID != scope.ProfileID ||
		saved.MobileScope.ExpectedRevision != execution.ExpectedRevision || !reflect.DeepEqual(saved.MobileScope.Original, execution.Original) ||
		saved.Request != execution.Request || saved.MessageID != execution.MessageID {
		return ErrConflict
	}
	if execution.Operation == CheckRequirements {
		if !saved.validRequirements(scope.JobID) || saved.RequirementsHash != execution.SourceFingerprint || execution.Scoring.Profile == nil {
			return ErrConflict
		}
		return s.checkOtherWriters(ctx, tx, scope.ApplicationID, scope.JobID, false)
	} else if execution.Operation == WriteMessage {
		hash, err := domain.CanonicalMobileJSONHash(execution.Message)
		if err != nil || !saved.validMessage(scope.JobID) || *saved.Message != execution.Message.Command || hash != saved.MessageHash {
			return ErrConflict
		}
	} else if execution.Operation == PrepareInterview {
		if !saved.validPreparation(scope.JobID) || !saved.matchesPreparation(execution.Interview) {
			return ErrConflict
		}
	} else if execution.Operation == DocumentWriteEmail {
		if saved.Kind != domain.DocumentKindEmail || saved.Target != nil || saved.Mode != "" || saved.Viewing != "" || saved.MessageID != "" || saved.Request != "" || execution.TargetUnitID != "" {
			return ErrConflict
		}
		current, err := s.emailInputs(ctx, tx, scope)
		if err != nil {
			return err
		}
		hash, err := current.hash(execution.OriginalUnits)
		if err != nil {
			return err
		}
		if hash != saved.EmailHash || !reflect.DeepEqual(current, execution.Email) {
			return ErrConflict
		}
	} else if execution.Operation == DocumentAsk || execution.Operation == DocumentRefineSet {
		if execution.Operation == DocumentRefineSet {
			digest, err := domain.CanonicalMobileJSONHash(execution.drafts)
			if err != nil {
				return err
			}
			if !saved.validDocumentSet() || !reflect.DeepEqual(saved.Originals, execution.Originals) || digest != saved.DocumentsHash {
				return ErrConflict
			}
		} else if saved.Mode != "ask" || saved.Viewing != "" || saved.Kind != "" || saved.Target != nil {
			return ErrConflict
		}
		history, hash, err := s.questionHistory(ctx, tx, saved)
		if err != nil {
			return err
		}
		if hash != saved.HistoryHash || !reflect.DeepEqual(history, execution.Conversation) {
			return ErrConflict
		}
	} else if execution.Operation == DocumentRefine {
		var target *refinedReference
		var label string
		if execution.TargetUnitID != "" {
			unit, ok := refinementTarget(execution.OriginalUnits, execution.TargetUnitID)
			if !ok {
				return ErrConflict
			}
			label = unit.Label
			target = &refinedReference{Document: scope.Kind, UnitID: unit.ID}
		}
		if saved.Viewing != scope.Kind || saved.Mode != "change" || !reflect.DeepEqual(saved.Target, target) {
			return ErrConflict
		}
		var matches bool
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "ChatMessage" WHERE id=? AND "applicationId"=? AND role='USER' AND text=? AND COALESCE("targetUnit",'')=?)`), execution.MessageID, scope.ApplicationID, execution.Request, label).Scan(&matches); err != nil {
			return err
		}
		if !matches {
			return ErrConflict
		}
	} else if saved.Kind != scope.Kind || saved.Target != nil || execution.TargetUnitID != "" {
		return ErrConflict
	}
	if err := s.checkOtherWriters(ctx, tx, scope.ApplicationID, scope.JobID, false); err != nil {
		return err
	}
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
	err := s.documentAITransaction(ctx, execution.Scope.Kind, execution.Operation, func(tx *sql.Tx) error {
		var err error
		var source checkedDocument
		changed, source, err = checkDocumentSource(ctx, tx, s, execution)
		if err != nil {
			return err
		}
		if changed || (execution.Operation == DocumentRefine || execution.Operation == DocumentWriteEmail) && !bytes.Equal(source.units.Raw, execution.OriginalUnits) {
			return fmt.Errorf("document revision changed: %w", ErrConflict)
		}
		if err := s.verifyDocumentInputs(ctx, tx, execution); err != nil {
			return err
		}
		return s.reserveGoProviderTx(ctx, tx, execution.Scope.JobID, execution.Scope.ApplicationID, "DOCUMENT_AI", "application", execution.AttemptRevision, now)
	})
	if changed {
		return ErrConflict
	}
	return err
}
