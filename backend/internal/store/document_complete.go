package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

type DocumentOutcome struct {
	Changed    bool
	DocumentID string
	MessageID  string
	Edited     int
}

// CompleteDocument finalizes the source-guarded model result, response and
// durable attempt atomically. Only Go-owned jobs can reach the terminal phase.
func (s *Store) CompleteDocument(ctx context.Context, execution DocumentExecution, answer DocumentAnswer, now time.Time) (DocumentOutcome, error) {
	var result DocumentOutcome
	err := s.documentAITransaction(ctx, execution.Scope.Kind, execution.Operation, func(tx *sql.Tx) error {
		if execution.Scope.JobID == "" || execution.AttemptRevision < 1 {
			return ErrValidation
		}
		current, err := s.lockUnitCurrent(ctx, tx, execution.Scope.ApplicationID, "DOCUMENT_AI", "application")
		if err != nil {
			return err
		}
		if err := requireDocumentAttempt(current, execution); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET id=id WHERE id=?`), execution.Scope.ApplicationID); err != nil {
			return err
		}
		changed, source, err := checkDocumentSource(ctx, tx, s, execution)
		if err != nil {
			return err
		}
		if execution.Changed || changed {
			return ErrConflict
		}
		if err := s.verifyDocumentInputs(ctx, tx, execution); err != nil {
			return err
		}
		if !execution.ProviderStarted || current.phase != "PROVIDER_STARTED" || !current.providerStartedValue() || answer.PromptVersion == "" {
			return ErrConflict
		}
		if execution.Operation == CheckRequirements {
			return s.completeRequirements(ctx, tx, execution, source, answer, now)
		}
		if execution.Operation == WriteMessage {
			return s.completeMessage(ctx, tx, execution, source, answer, now)
		}
		if execution.Operation == PrepareInterview {
			return s.completePreparation(ctx, tx, execution, source, answer, now)
		}
		if execution.Operation == DocumentGenerate {
			return s.completeDocumentCreate(ctx, tx, execution, source, answer, now, &result)
		}
		if execution.Operation == DocumentWriteEmail {
			return s.completeEmail(ctx, tx, execution, source, answer, now, &result)
		}
		if execution.Operation == DocumentRefine {
			return s.completeDocumentRefine(ctx, tx, execution, source, answer, now, &result)
		}
		if execution.Operation == DocumentRefineSet {
			return s.completeDocumentSet(ctx, tx, execution, source, answer, now, &result)
		}
		if execution.Operation == DocumentAsk {
			return s.completeQuestion(ctx, tx, execution, answer, now, &result)
		}
		return ErrValidation
	})
	return result, err
}

func requireDocumentAttempt(current *unitCurrent, execution DocumentExecution) error {
	if current == nil || current.jobID != execution.Scope.JobID || current.attemptRevision == nil || *current.attemptRevision != execution.AttemptRevision {
		return ErrConflict
	}
	if current.phase != "PREPARING" && current.phase != "PROVIDER_STARTED" && current.phase != "COMMITTED" {
		return ErrConflict
	}
	return nil
}

func (s *Store) commitDocumentAttempt(ctx context.Context, tx *sql.Tx, execution DocumentExecution, result json.RawMessage, now time.Time) error {
	if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt" SET phase='COMMITTED' WHERE "jobId"=?
		AND "attemptRevision"=? AND phase='PROVIDER_STARTED' AND "providerStarted"=TRUE AND "supersededAt" IS NULL`), execution.Scope.JobID, execution.AttemptRevision)); err != nil {
		return err
	}
	if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='DONE',result=`+s.jsonPlaceholder()+`,error=NULL,step=NULL,"finishedAt"=?,"updatedAt"=?
		WHERE id=? AND status='RUNNING'`), string(result), timestampArg(s.dialect, now), timestampArg(s.dialect, now), execution.Scope.JobID)); err != nil {
		return err
	}
	return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt" SET phase='SUCCEEDED',"finishedAt"=?
		WHERE "jobId"=? AND "attemptRevision"=? AND phase='COMMITTED' AND "supersededAt" IS NULL`),
		now.UTC().Format("2006-01-02T15:04:05.000Z"), execution.Scope.JobID, execution.AttemptRevision))
}

func (s *Store) completeDocumentCreate(ctx context.Context, tx *sql.Tx, execution DocumentExecution, source checkedDocument, answer DocumentAnswer, now time.Time, result *DocumentOutcome) error {
	encoded, err := json.Marshal(answer.Units)
	if err != nil || !validGeneratedUnits(answer.Units) {
		return ErrValidation
	}
	var exists bool
	if answer.ThemeID != "" {
		exists = false
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "Theme" WHERE id=?)`), answer.ThemeID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			answer.ThemeID = ""
		}
	}
	var trimmed any
	if len(answer.Trimmed) > 0 {
		data, marshalErr := json.Marshal(answer.Trimmed)
		if marshalErr != nil {
			return marshalErr
		}
		trimmed = string(data)
	}
	documentID, err := randomid.New("doc_")
	if err != nil {
		return err
	}
	if err := oneRow(tx.ExecContext(ctx, s.rebind(`INSERT INTO "Document" (id,"applicationId",kind,units,trimmed,"themeId","writtenWith","updatedAt") VALUES (?,?,?,`+s.jsonPlaceholder()+`,`+s.jsonPlaceholder()+`,?,?,?)`),
		documentID, execution.Scope.ApplicationID, string(execution.Scope.Kind), string(encoded), trimmed, emptyNonNil(answer.ThemeID), answer.PromptVersion, timestampArg(s.dialect, now))); err != nil {
		return err
	}
	state := map[string]any{"trimmed": answer.Trimmed}
	if len(answer.Trimmed) == 0 {
		state["trimmed"] = nil
	}
	layout, ok := validSnapshotSectionLayoutJSON(source.sections.Raw)
	if execution.Scope.Kind == domain.DocumentKindResume && ok && layout.SkillsOf != nil {
		state["skillsOf"] = layout.SkillsOf
	}
	stateData, err := json.Marshal(state)
	if err != nil {
		return err
	}
	versionID, err := randomid.New("ver_")
	if err != nil {
		return err
	}
	placeholder := s.jsonPlaceholder()
	if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "DocumentVersion" (id,"documentId",units,cause,detail,state,"writtenWith","createdAt" ) VALUES (?,?,`+placeholder+`,'WRITTEN','',`+placeholder+`,?,?)`),
		versionID, documentID, string(encoded), string(stateData), answer.PromptVersion, timestampArg(s.dialect, nextEntryRevision(now, now))); err != nil {
		return err
	}
	jobResult, err := json.Marshal(map[string]string{"applicationId": execution.Scope.ApplicationID})
	if err != nil {
		return err
	}
	if err := s.advanceUnsentRevision(ctx, tx, execution.Scope.ApplicationID, execution.Scope.ProfileID, source.appRevision, now); err != nil {
		return err
	}
	if err := s.commitDocumentAttempt(ctx, tx, execution, jobResult, now); err != nil {
		return err
	}
	result.DocumentID = documentID
	return nil
}

func validGeneratedUnits(units []domain.DocumentUnit) bool {
	if len(units) == 0 {
		return false
	}
	seen := map[string]bool{}
	for _, unit := range units {
		if documentTrim(unit.ID) == "" || len(utf16.Encode([]rune(unit.Label))) > 200 || len(utf16.Encode([]rune(unit.Text))) > 50000 || seen[unit.ID] {
			return false
		}
		seen[unit.ID] = true
	}
	return true
}

func emptyNonNil(value string) any {
	if documentTrim(value) == "" {
		return nil
	}
	return value
}
