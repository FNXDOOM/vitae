package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type DocumentOperation string

const (
	DocumentGenerate   DocumentOperation = "generate"
	DocumentWriteEmail DocumentOperation = "writeEmail"
	DocumentRefine     DocumentOperation = "refine"
	DocumentAsk        DocumentOperation = "ask"
	// QuestionScope is only a job/receipt discriminator, never a saved document kind.
	QuestionScope domain.DocumentKind = "QUESTION"
)

type DocumentExecution struct {
	Scoring             ScoreSource
	Message             MessageInputs
	Scope               domain.DocumentJobScope
	Operation           DocumentOperation
	AttemptRevision     int64
	ExpectedRevision    string
	Original            *DocumentOriginal
	Originals           DocumentSet
	drafts              []setDraft
	Request             string
	TargetUnitID        string
	MessageID           string
	ProfileID           string
	Frozen              json.RawMessage
	Language            string
	Tone                string
	PostingText         string
	Extracted           json.RawMessage
	Match               json.RawMessage
	Company             string
	Location            string
	Facts               []string
	ProviderStarted     bool
	Changed             bool
	OriginalUnits       json.RawMessage
	Email               EmailInputs
	Interview           PreparationRound
	OriginalTrimmed     json.RawMessage
	Conversation        []QuestionTurn
	Reference           time.Time
	OriginalWrittenWith string
	SourceFingerprint   string
}

type DocumentEdit struct {
	Document           domain.DocumentKind `json:"document"`
	UnitID             string              `json:"unitId"`
	Text               string              `json:"text"`
	PreviousText       string              `json:"previousText"`
	Unverified         *[]string           `json:"unverified,omitempty"`
	PreviousUnverified *[]string           `json:"previousUnverified,omitempty"`
	Serves             *[]string           `json:"serves,omitempty"`
}

type DocumentAnswer struct {
	Requirements              []RequirementAnswer
	Subject, Body             string
	ContactName, ContactEmail string
	Units                     []domain.DocumentUnit
	Trimmed                   []domain.TrimmedEntry
	ThemeID                   string
	PromptVersion             string
	Reply                     string
	Edits                     []DocumentEdit
	Tone                      string
	PreviousTone              string
	Checklist                 []domain.PrepItem
}

// QueuedDocumentIDs never includes unit, write-documents or legacy jobs.
func (s *Store) QueuedDocumentIDs(ctx context.Context, limit int) ([]string, error) {
	if limit < 1 || limit > 100 {
		return nil, ErrValidation
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT j.id FROM "GoJobExecution" g
		JOIN "Job" j ON j.id=g."jobId"
		JOIN "MobileRegenerationAttempt" a ON a."jobId"=j.id AND a."applicationId"=j."applicationId"
		WHERE j.type IN `+documentJobTypes+` AND j.status='QUEUED'
		AND a.phase='QUEUED' AND a.kind='DOCUMENT_AI' AND a."unitId"='application'
		AND a."providerStarted"=FALSE AND a."supersededAt" IS NULL
		`+enabledDocumentJobs+` ORDER BY j."createdAt",j.id LIMIT ?`), s.webDocumentFingerprint != "", s.emailRefinement, s.emailWriting, s.documentSetRefinement, s.interviewPreparation, s.messageWriting, s.requirementScorerReady != nil, limit)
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

// ClaimDocument takes ownership once and captures a source for both prompt
// construction and final-version comparison. No provider is constructed here.
func (s *Store) ClaimDocument(ctx context.Context, jobID string, now time.Time) (DocumentExecution, bool, error) {
	var execution DocumentExecution
	if emailJob(jobID) && !s.emailRefinement && !s.emailWriting || documentSetJob(jobID) && !s.documentSetRefinement {
		return execution, false, ErrUnauthorized
	}
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		execution = DocumentExecution{}
		var raw jsonColumn
		var jobType, storedApp, status string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT j.type,j.input,j."applicationId",j.status
			FROM "GoJobExecution" g JOIN "Job" j ON j.id=g."jobId"
			WHERE g."jobId"=? AND j.type IN `+documentJobTypes), jobID).Scan(&jobType, &raw, &storedApp, &status)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil || status != "QUEUED" {
			return err
		}
		if jobType == "prepare-interview" && !s.interviewPreparation || jobType == "write-email" && !s.emailWriting || emailJob(jobID) && jobType == "refine" && !s.emailRefinement {
			return ErrUnauthorized
		}
		var input documentJobInput
		if jobType == "write-message" && !s.messageWriting || jobType == "check-requirements" && s.requirementScorerReady == nil {
			return ErrUnauthorized
		}
		if !raw.Valid || json.Unmarshal(raw.Raw, &input) != nil || !matchesDocumentJob(raw.Raw, domain.DocumentJobScope{
			JobID: jobID, ProfileID: input.MobileScope.ProfileID, ApplicationID: storedApp, TokenID: input.MobileScope.TokenID, Kind: input.MobileScope.Kind,
		}) {
			return fmt.Errorf("%w: document source scope", ErrLegacyExecution)
		}
		if input.ApplicationID != storedApp || input.MobileScope.ApplicationID != storedApp || input.Source.ProfileID != input.MobileScope.ProfileID {
			return fmt.Errorf("%w: source identity", ErrLegacyExecution)
		}
		execution.Scope = domain.DocumentJobScope{JobID: jobID, ProfileID: input.MobileScope.ProfileID, ApplicationID: storedApp, TokenID: input.MobileScope.TokenID, Kind: input.MobileScope.Kind}
		if !s.acceptsDocumentOwner(execution.Scope.TokenID) {
			return ErrUnauthorized
		}
		if strings.HasPrefix(jobID, webDocumentJobPrefix) != strings.HasPrefix(execution.Scope.TokenID, "web_") ||
			emailJob(jobID) != (execution.Scope.Kind == domain.DocumentKindEmail) ||
			documentSetJob(jobID) != (execution.Scope.Kind == DocumentSetScope) ||
			(jobType == "prepare-interview") != (execution.Scope.Kind == InterviewScope) ||
			(jobType == "check-requirements") != (execution.Scope.Kind == RequirementsScope) || requirementJob(jobID) != (jobType == "check-requirements") ||
			(jobType == "write-message") != (execution.Scope.Kind == MessageScope) || messageJob(jobID) != (jobType == "write-message") ||
			input.WebBinding != s.webDocumentBinding(execution.Scope.TokenID, jobID) {
			return errors.Join(ErrLegacyExecution, ErrUnauthorized)
		}
		if input.WebBinding != "" {
			if err := s.requireWritableToken(ctx, tx, execution.Scope.TokenID, now); err != nil {
				if errors.Is(err, ErrUnauthorized) {
					// A revoked or expired session ID is never reissued.
					return errors.Join(ErrLegacyExecution, err)
				}
				return err
			}
		}
		execution.ExpectedRevision = input.MobileScope.ExpectedRevision
		execution.Original = input.MobileScope.Original
		if jobType == "write-email" {
			if execution.Scope.Kind != domain.DocumentKindEmail || input.Kind != domain.DocumentKindEmail || input.Target != nil || input.Viewing != "" || input.Mode != "" || input.Request != "" || input.MessageID != "" || input.EmailHash == "" {
				return fmt.Errorf("%w: email writing shape", ErrLegacyExecution)
			}
			execution.Operation = DocumentWriteEmail
		} else if execution.Scope.Kind == domain.DocumentKindEmail && (jobType != "refine" || input.Target != nil && !emailPart(input.Target.UnitID)) {
			return fmt.Errorf("%w: email job shape", ErrLegacyExecution)
		}
		if execution.Scope.Kind == RequirementsScope {
			if !input.validRequirements(jobID) {
				return ErrLegacyExecution
			}
			execution.Operation = CheckRequirements
			execution.SourceFingerprint = input.RequirementsHash
		} else if execution.Scope.Kind == MessageScope {
			if !input.validMessage(jobID) {
				return ErrLegacyExecution
			}
			execution.Operation = WriteMessage
			execution.Message.Command = *input.Message
			execution.Reference = now
		} else if execution.Scope.Kind == InterviewScope {
			if !input.validPreparation(jobID) {
				return ErrLegacyExecution
			}
			execution.Operation = PrepareInterview
		} else if execution.Scope.Kind == DocumentSetScope {
			if jobType != "refine" || !input.validDocumentSet() {
				return ErrLegacyExecution
			}
			execution.Operation, execution.Request, execution.MessageID, execution.Originals = DocumentRefineSet, input.Request, input.MessageID, input.Originals
			var digest string
			execution.Conversation, digest, err = s.questionHistory(ctx, tx, input)
			if errors.Is(err, ErrConflict) || err == nil && digest != input.HistoryHash {
				return errors.Join(ErrLegacyExecution, ErrConflict)
			}
			if err != nil {
				return err
			}
		} else if execution.Scope.Kind == QuestionScope {
			if jobType != "refine" || input.Mode != "ask" || input.Target != nil || input.Viewing != "" || input.Kind != "" || execution.Original != nil ||
				!validStoredID(input.MessageID, 100) || documentTrim(input.Request) == "" || utf16Units(input.Request) > 2000 || containsNUL(input.Request) {
				return fmt.Errorf("%w: question shape", ErrLegacyExecution)
			}
			execution.Operation, execution.MessageID, execution.Request = DocumentAsk, input.MessageID, input.Request
			var hash string
			execution.Conversation, hash, err = s.questionHistory(ctx, tx, input)
			// Only a stale conversation is permanent. A transaction-level
			// serialization conflict must leave the attempt queued.
			if errors.Is(err, ErrConflict) || err == nil && hash != input.HistoryHash {
				return errors.Join(ErrLegacyExecution, ErrConflict)
			}
			if err != nil {
				return err
			}
		} else if jobType == "write-document" {
			execution.Operation = DocumentGenerate
			if input.Kind != input.MobileScope.Kind || execution.Original != nil || input.Target != nil {
				return fmt.Errorf("%w: generate shape", ErrLegacyExecution)
			}
		} else if jobType == "refine" {
			execution.Operation = DocumentRefine
			execution.Request = input.Request
			execution.MessageID = input.MessageID
			if input.Viewing != input.MobileScope.Kind || execution.Original == nil || input.Mode != "change" || documentTrim(input.Request) == "" || !validStoredID(input.MessageID, 100) {
				return fmt.Errorf("%w: refine shape", ErrLegacyExecution)
			}
			if input.Target != nil {
				if input.Target.Document != input.Viewing || !EditableRefinementUnit(input.Target.UnitID) {
					return fmt.Errorf("%w: refinement target", ErrLegacyExecution)
				}
				execution.TargetUnitID = input.Target.UnitID
			}
		}
		if err := tx.QueryRowContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt" SET phase='PREPARING'
			WHERE "jobId"=? AND "applicationId"=? AND phase='QUEUED' AND kind='DOCUMENT_AI' AND "unitId"='application'
			AND "providerStarted"=FALSE AND "supersededAt" IS NULL RETURNING "attemptRevision"`), jobID, storedApp).Scan(&execution.AttemptRevision); errors.Is(err, sql.ErrNoRows) {
			execution = DocumentExecution{}
			return nil
		} else if err != nil {
			return err
		}
		step := "Writing"
		if execution.Operation == CheckRequirements {
			step = "Checking the requirements"
		}
		if execution.Operation == WriteMessage {
			step = "Drafting your answer"
			if input.Message.Kind == "follow-up" {
				step = "Drafting a follow-up"
			}
		}
		if execution.Operation == PrepareInterview {
			step = "Getting you ready"
		} else if execution.Operation == DocumentRefine || execution.Operation == DocumentRefineSet {
			step = "Refining"
		} else if execution.Operation == DocumentAsk {
			step = "Answering"
		}
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='RUNNING',step=?,"startedAt"=?,"updatedAt"=? WHERE id=? AND status='QUEUED'`),
			step, timestampArg(s.dialect, now), timestampArg(s.dialect, now), jobID)); err != nil {
			return err
		}
		if execution.Operation == CheckRequirements {
			execution.ProfileID = input.Source.ProfileID
			changed, source, err := checkDocumentSource(ctx, tx, s, execution)
			execution.Changed, execution.Scoring = changed, source.scoring
			return err
		}
		var frozen, extracted, match jsonColumn
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT "profileId",language,tone,"postingText",frozen,extracted,match,company,location,"updatedAt"
			FROM "Application" WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`), storedApp, input.Source.ProfileID).
			Scan(&execution.ProfileID, &execution.Language, &execution.Tone, &execution.PostingText, &frozen, &extracted, &match, &execution.Company, &execution.Location, new(timestamp)); err != nil {
			return notFoundOrWrap("document application", err)
		}
		execution.Frozen = append([]byte(nil), frozen.Raw...)
		execution.Extracted = append([]byte(nil), extracted.Raw...)
		execution.Match = append([]byte(nil), match.Raw...)
		execution.Facts, err = s.currentDocumentFacts(ctx, tx, storedApp)
		if err != nil {
			return err
		}
		var written string
		if execution.Operation == DocumentRefine && execution.Scope.Kind == domain.DocumentKindResume {
			if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COALESCE("writtenWith",'') FROM "Document" WHERE id=?`), execution.Original.ID).Scan(&written); err != nil {
				return notFoundOrWrap("original document", err)
			}
			execution.OriginalWrittenWith = written
		}
		changed, source, err := checkDocumentSource(ctx, tx, s, execution)
		if err != nil {
			return err
		}
		execution.Changed = changed
		if !changed && execution.Operation == PrepareInterview {
			execution.Interview = source.interview
			execution.Changed = !input.matchesPreparation(source.interview)
		}
		if !changed && execution.Operation == WriteMessage {
			execution.Message = source.message
			hash, err := domain.CanonicalMobileJSONHash(source.message)
			if err != nil {
				return err
			}
			execution.Changed = hash != input.MessageHash
		}
		if !changed && execution.Operation == DocumentRefineSet {
			execution.drafts = source.drafts
			execution.Changed = source.documentsHash != input.DocumentsHash
		}
		if !changed && (execution.Operation == DocumentRefine || execution.Operation == DocumentWriteEmail) {
			execution.OriginalUnits = append([]byte(nil), source.units.Raw...)
		}
		if !changed && execution.Operation == DocumentWriteEmail {
			execution.Email, err = s.emailInputs(ctx, tx, execution.Scope)
			if errors.Is(err, ErrConflict) {
				// Unreadable saved paragraphs cannot be sent. Retire only the
				// owned, undispatched attempt after this transaction rolls back.
				return errors.Join(ErrLegacyExecution, err)
			}
			if err != nil {
				return err
			}
			hash, err := execution.Email.hash(execution.OriginalUnits)
			if err != nil {
				return err
			}
			execution.Changed = hash != input.EmailHash
		}
		return nil
	})
	return execution, err == nil && execution.Scope.JobID != "", err
}
