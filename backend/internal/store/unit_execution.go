package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const preProviderError = "This mobile rewrite stopped before generation started."

type UnitExecution struct {
	Scope           domain.UnitRegenerationScope
	Revision        int64
	From            string
	Units           []domain.DocumentUnit
	Frozen          json.RawMessage
	ProfileID       string
	Language        string
	Tone            string
	PostingText     string
	Extracted       json.RawMessage
	Facts           []string
	Changed         bool
	ProviderStarted bool
}

type UnitAnswer struct {
	Text          string
	Unverified    *[]string
	PromptVersion string
}

type UnitOutcome struct {
	Outcome          string
	VersionID        string
	Previous         domain.DocumentUnit
	Unit             domain.DocumentUnit
	DocumentRevision time.Time
	Changed          bool
}

// QueuedUnitIDs selects only Go-created unit executions, never a legacy,
// full-document, unrelated or already claimed job.
func (s *Store) QueuedUnitIDs(ctx context.Context, limit int) ([]string, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrValidation
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT j.id FROM "GoJobExecution" g
		JOIN "Job" j ON j.id=g."jobId"
		JOIN "MobileRegenerationAttempt" a ON a."jobId"=j.id AND a."applicationId"=j."applicationId"
		WHERE j.type='regenerate-unit' AND j.status='QUEUED' AND a.phase='QUEUED'
		AND a.kind IN ('RESUME','COVER_LETTER')
		AND a."providerStarted"=FALSE AND a."supersededAt" IS NULL
		ORDER BY j."createdAt",j.id LIMIT ?`), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ClaimUnit moves QUEUED to PREPARING and records the job's step before any
// provider call. The captured attempt revision fences every subsequent write.
func (s *Store) ClaimUnit(ctx context.Context, jobID string, now time.Time) (UnitExecution, bool, error) {
	var execution UnitExecution
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		execution = UnitExecution{}
		var revision int64
		var input jsonColumn
		var storedApp, status string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT j.input,j."applicationId",j.status
			FROM "GoJobExecution" g JOIN "Job" j ON j.id=g."jobId"
			WHERE g."jobId"=? AND j.type='regenerate-unit'`), jobID).
			Scan(&input, &storedApp, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if status != "QUEUED" {
			return nil
		}
		var kind, unitID string
		err = tx.QueryRowContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt" SET phase='PREPARING'
			WHERE "jobId"=? AND "applicationId"=? AND kind IN ('RESUME','COVER_LETTER')
			AND phase='QUEUED' AND "providerStarted"=FALSE AND "supersededAt" IS NULL
			RETURNING "attemptRevision",kind,"unitId"`), jobID, storedApp).Scan(&revision, &kind, &unitID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Job"
			SET status='RUNNING',"startedAt"=?,step='Rewriting',"updatedAt"=? WHERE id=? AND status='QUEUED'`),
			timestampArg(s.dialect, now), timestampArg(s.dialect, now), jobID)); err != nil {
			return err
		}
		var stored unitJobInput
		if !input.Valid || json.Unmarshal(input.Raw, &stored) != nil || stored.MobileScope == nil || stored.ApplicationID != storedApp ||
			string(stored.Document) != kind || stored.UnitID != unitID {
			return fmt.Errorf("%w: invalid mobile input", ErrLegacyExecution)
		}
		execution.Scope = domain.UnitRegenerationScope{
			JobID: jobID, ProfileID: stored.MobileScope.ProfileID, ApplicationID: storedApp,
			TokenID: stored.MobileScope.TokenID, UnitID: stored.UnitID, Kind: stored.Document,
		}
		execution.Revision, execution.From = revision, stored.From
		var profile sql.NullString
		var units, frozen, extracted jsonColumn
		var contentMissing bool
		documentErr := tx.QueryRowContext(ctx, s.rebind(`SELECT units FROM "Document" WHERE "applicationId"=? AND kind=?`), storedApp, string(stored.Document)).Scan(&units)
		if errors.Is(documentErr, sql.ErrNoRows) {
			contentMissing = true
		} else if documentErr != nil {
			return documentErr
		}
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT "profileId",language,tone,"postingText",frozen,extracted
			FROM "Application" WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`),
			storedApp, stored.MobileScope.ProfileID).Scan(&profile, &execution.Language, &execution.Tone, &execution.PostingText, &frozen, &extracted); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: invalid mobile input", ErrLegacyExecution)
			}
			return err
		}
		if !profile.Valid || profile.String == "" {
			return fmt.Errorf("%w: invalid mobile input", ErrLegacyExecution)
		}
		execution.ProfileID = profile.String
		execution.Frozen, execution.Extracted = append([]byte(nil), frozen.Raw...), append([]byte(nil), extracted.Raw...)
		if contentMissing {
			execution.Changed = true
			return nil
		}
		execution.Units = rewriteUnits(units.Raw)
		if execution.Units == nil {
			return fmt.Errorf("%w: invalid mobile input", ErrLegacyExecution)
		}
		unit, found := findUnit(execution.Units, stored.UnitID)
		execution.Changed = !found || unit.Text != stored.From
		factRows, err := tx.QueryContext(ctx, s.rebind(`SELECT text FROM "Fact" WHERE "applicationId"=? ORDER BY sort,"createdAt"`), storedApp)
		if err != nil {
			return err
		}
		defer factRows.Close()
		for factRows.Next() {
			var fact string
			if err := factRows.Scan(&fact); err != nil {
				return err
			}
			if fact = documentTrim(fact); fact != "" {
				execution.Facts = append(execution.Facts, fact)
			}
		}
		return factRows.Err()
	})
	return execution, err == nil && execution.Scope.JobID != "", err
}

func (s *Store) reserveGoProviderTx(ctx context.Context, tx *sql.Tx, jobID, appID, kind, unitID string, attemptRevision int64, now time.Time) error {
	return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt"
		SET phase='PROVIDER_STARTED',"providerStarted"=TRUE,"providerStartedAt"=?
		WHERE "jobId"=? AND "applicationId"=? AND kind=? AND "unitId"=? AND "attemptRevision"=? AND phase='PREPARING'
		AND "providerStarted"=FALSE AND "supersededAt" IS NULL`),
		now.UTC().Format("2006-01-02T15:04:05.000Z"), jobID, appID, kind, unitID, attemptRevision))
}

func (s *Store) authorizeUnit(ctx context.Context, tx *sql.Tx, scope domain.UnitRegenerationScope, now time.Time) error {
	if strings.HasPrefix(scope.TokenID, "web_") {
		return ErrUnauthorized
	}
	if err := s.requireWritableToken(ctx, tx, scope.TokenID, now); err != nil {
		return err
	}
	if err := s.verifyUnitRegeneration(ctx, tx, scope); err != nil {
		return err
	}
	stmt := `SELECT 1 FROM "GoJobExecution" g JOIN "Job" j ON g."jobId"=j.id
		JOIN "Application" a ON a.id=j."applicationId"
		WHERE j.id=? AND j.status='RUNNING' AND a."profileId"=? AND a."archivedAt" IS NULL AND a."awaitingReview"=false`
	if s.dialect == DialectPostgres {
		stmt += ` FOR SHARE`
	}
	var bound int
	err := tx.QueryRowContext(ctx, s.rebind(stmt), scope.JobID, scope.ProfileID).Scan(&bound)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	return s.checkOtherWriters(ctx, tx, scope.ApplicationID, scope.JobID, true)
}

// ReserveProvider commits the provider boundary before the HTTP call starts.
func (s *Store) ReserveUnitProvider(ctx context.Context, execution UnitExecution, now time.Time) error {
	if execution.ProviderStarted || execution.Changed || execution.Revision < 1 {
		return ErrConflict
	}
	return s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.authorizeUnit(ctx, tx, execution.Scope, now); err != nil {
			return err
		}
		var raw jsonColumn
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT units FROM "Document" WHERE "applicationId"=? AND kind=?`), execution.Scope.ApplicationID, string(execution.Scope.Kind)).Scan(&raw); err != nil {
			return err
		}
		unit, ok := findUnit(rewriteUnits(raw.Raw), execution.Scope.UnitID)
		if !ok || unit.Text != execution.From {
			return ErrConflict
		}
		scope := execution.Scope
		return s.reserveGoProviderTx(ctx, tx, scope.JobID, scope.ApplicationID, string(scope.Kind), scope.UnitID, execution.Revision, now)
	})
}

// CompleteUnit compares the unit again, saves metadata/history and closes the
// attempt with its document in one transaction. There is no provider save once.
func (s *Store) CompleteUnit(ctx context.Context, execution UnitExecution, answer UnitAnswer, now time.Time) (UnitOutcome, error) {
	var result UnitOutcome
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		// Serialize independent unit saves before taking shared authorization
		// locks. Both can advance the same draft's first-send revision.
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET id=id WHERE id=? AND "profileId"=?`),
			execution.Scope.ApplicationID, execution.Scope.ProfileID); err != nil {
			return err
		}
		if err := s.authorizeUnit(ctx, tx, execution.Scope, now); err != nil {
			return err
		}
		current, err := s.lockUnitCurrent(ctx, tx, execution.Scope.ApplicationID, string(execution.Scope.Kind), execution.Scope.UnitID)
		if err != nil {
			return err
		}
		if current == nil || current.jobID != execution.Scope.JobID || current.attemptRevision == nil || *current.attemptRevision != execution.Revision {
			return ErrConflict
		}
		if current.phase != "PREPARING" && current.phase != "PROVIDER_STARTED" && current.phase != "COMMITTED" {
			return ErrConflict
		}
		var docID string
		var raw, trimmed jsonColumn
		var documentRevision, appRevision timestamp
		var sections jsonColumn
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT d.id,d.units,d.trimmed,d."updatedAt",a.sections,a."updatedAt"
			FROM "Document" d JOIN "Application" a ON a.id=d."applicationId"
			WHERE a.id=? AND d.kind=?`), execution.Scope.ApplicationID, string(execution.Scope.Kind)).Scan(&docID, &raw, &trimmed, &documentRevision, &sections, &appRevision); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return s.completeChangedUnit(ctx, tx, execution, current, &result, now)
			}
			return err
		}
		units := rewriteUnits(raw.Raw)
		if units == nil {
			return fmt.Errorf("%w: invalid mobile input", ErrLegacyExecution)
		}
		index := -1
		var currentUnit domain.DocumentUnit
		for i, unit := range units {
			if unit.ID == execution.Scope.UnitID {
				index, currentUnit = i, unit
				break
			}
		}
		if index < 0 || currentUnit.Text != execution.From {
			return s.completeChangedUnit(ctx, tx, execution, current, &result, now)
		}
		if execution.ProviderStarted == false || current.phase != "PROVIDER_STARTED" || !current.providerStartedValue() {
			return ErrConflict
		}
		if answer.Text == "" || answer.PromptVersion == "" {
			return ErrValidation
		}
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt"
			SET phase='COMMITTED' WHERE "jobId"=? AND "attemptRevision"=?
			AND phase='PROVIDER_STARTED' AND "providerStarted"=TRUE AND "supersededAt" IS NULL`), execution.Scope.JobID, execution.Revision)); err != nil {
			return err
		}
		previous, _ := findUnit(units, execution.Scope.UnitID)
		units[index].Text = answer.Text
		units[index].Unverified = copyStringsPointer(answer.Unverified)
		encoded, err := json.Marshal(units)
		if err != nil {
			return err
		}
		revision := nextEntryRevision(now, documentRevision.Time)
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Document" SET units=`+s.jsonPlaceholder()+`,"updatedAt"=?
			WHERE id=? AND "updatedAt"=?`), string(encoded), timestampArg(s.dialect, revision), docID, timestampArg(s.dialect, documentRevision.Time))); err != nil {
			return err
		}
		state := map[string]any{"trimmed": nil}
		if trimmed.Valid && len(strings.TrimSpace(string(trimmed.Raw))) > 0 && string(trimmed.Raw) != "[]" {
			state["trimmed"] = json.RawMessage(trimmed.Raw)
		}
		if execution.Scope.Kind == domain.DocumentKindResume {
			layout, _ := validSnapshotSectionLayoutJSON(sections.Raw)
			state["skillsOf"] = layout.SkillsOf
		}
		stateJSON, err := json.Marshal(state)
		if err != nil {
			return err
		}
		versionID, err := randomid.New("ver_")
		if err != nil {
			return err
		}
		versionTime, err := s.rewriteVersionTime(ctx, tx, docID, revision)
		if err != nil {
			return err
		}
		detail, _ := snapshotTruncateJSONUnits(utf16.Encode([]rune(currentUnit.Label)), 200)
		placeholder := s.jsonPlaceholder()
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "DocumentVersion"
			(id,"documentId",units,cause,detail,state,"writtenWith","createdAt")
			VALUES (?,?,`+placeholder+`,'REGENERATED',?,`+placeholder+`,?,?)`),
			versionID, docID, string(encoded), detail, string(stateJSON), answer.PromptVersion, timestampArg(s.dialect, versionTime)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM "DocumentVersion" WHERE "documentId"=? AND id NOT IN
			(SELECT id FROM "DocumentVersion" WHERE "documentId"=? ORDER BY "createdAt" DESC,id DESC LIMIT 50)`), docID, docID); err != nil {
			return err
		}
		if err := s.advanceUnsentRevision(ctx, tx, execution.Scope.ApplicationID, execution.Scope.ProfileID, appRevision.Time, now); err != nil {
			return err
		}
		updated, _ := findUnit(units, execution.Scope.UnitID)
		result = UnitOutcome{Outcome: "rewritten", VersionID: versionID, Previous: previous, Unit: updated, DocumentRevision: revision}
		return completeUnitAttempt(ctx, s, tx, execution, result, now)
	})
	return result, err
}

func (s *Store) completeChangedUnit(ctx context.Context, tx *sql.Tx, execution UnitExecution, current *unitCurrent, result *UnitOutcome, now time.Time) error {
	if current.phase == "PREPARING" || current.phase == "PROVIDER_STARTED" {
		if execution.ProviderStarted && !current.providerStartedValue() {
			return ErrConflict
		}
		result.Outcome = "changed"
		result.Changed = true
		return completeUnitAttempt(ctx, s, tx, execution, *result, now)
	}
	return ErrConflict
}

func completeUnitAttempt(ctx context.Context, s *Store, tx *sql.Tx, execution UnitExecution, result UnitOutcome, now time.Time) error {
	type outcome struct {
		Outcome   string               `json:"outcome"`
		VersionID string               `json:"versionId,omitempty"`
		Previous  *domain.DocumentUnit `json:"previous,omitempty"`
		Unit      *domain.DocumentUnit `json:"unit,omitempty"`
	}
	payload, err := json.Marshal(outcome{Outcome: result.Outcome, VersionID: result.VersionID, Previous: &result.Previous, Unit: &result.Unit})
	if result.Outcome == "changed" {
		payload = []byte(`{"outcome":"changed"}`)
	}
	if err != nil {
		return err
	}
	if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='DONE',result=`+s.jsonPlaceholder()+`,"finishedAt"=?,"updatedAt"=?
		WHERE id=? AND status='RUNNING'`), string(payload), timestampArg(s.dialect, now), timestampArg(s.dialect, now), execution.Scope.JobID)); err != nil {
		return err
	}
	if current, err := s.lockUnitCurrent(ctx, tx, execution.Scope.ApplicationID, string(execution.Scope.Kind), execution.Scope.UnitID); err != nil {
		return err
	} else if current == nil || current.attemptRevision == nil || *current.attemptRevision != execution.Revision || current.jobID != execution.Scope.JobID ||
		(result.Outcome == "rewritten" && current.phase != "COMMITTED") ||
		(result.Outcome == "changed" && current.phase != "PREPARING" && current.phase != "PROVIDER_STARTED") ||
		(result.Outcome != "changed" && result.Outcome != "rewritten") {
		return ErrConflict
	}
	return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt" SET phase='SUCCEEDED',"finishedAt"=?
		WHERE "jobId"=? AND "attemptRevision"=? AND "supersededAt" IS NULL
		AND (phase='COMMITTED' OR (phase='PREPARING' AND ?='changed') OR (phase='PROVIDER_STARTED' AND ?='changed'))`),
		now.UTC().Format("2006-01-02T15:04:05.000Z"), execution.Scope.JobID, execution.Revision, result.Outcome, result.Outcome))
}
