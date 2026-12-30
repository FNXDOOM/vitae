package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

type DocumentOriginal struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

type DocumentStartRequest struct {
	Message          *MessageCommand
	Scope            domain.DocumentJobScope
	ExpectedRevision string
	Original         *DocumentOriginal
	Originals        DocumentSet
	Request          string
	TargetUnitID     string
	Operation        string
	IdempotencyKey   string
	Now              time.Time
}

type DocumentStartResult struct {
	JobID     string
	Operation string
	Created   bool
	Replayed  bool
	Status    string
}

var ErrDocumentReplayExpired = errors.New("document job expired")

// Distinguish paused browser work before applying the queue limit. Authorization
// still requires the receipt, session and binding for this specific job.
const webDocumentJobPrefix = "job_web_"

// Use the same scoped store for HTTP requests and workers. Neither a session
// cookie nor the password fingerprint itself belongs in a durable job.
func (s *Store) WithWebDocumentAI(fingerprint string) *Store {
	scoped := *s
	scoped.webDocumentFingerprint = fingerprint
	return &scoped
}

func (s *Store) acceptsDocumentOwner(id string) bool {
	return id != "" && (!strings.HasPrefix(id, "web_") || s.webDocumentFingerprint != "")
}

func (s *Store) webDocumentBinding(token, job string) string {
	if !strings.HasPrefix(token, "web_") {
		return ""
	}
	return auth.HashToken("web-document:" + s.webDocumentFingerprint + ":" + token + ":" + job)
}

func (request DocumentStartRequest) operationHash() (string, error) {
	hash, err := domain.CanonicalMobileJSONHash(documentCommandInput{
		Operation: request.Operation, ProfileID: request.Scope.ProfileID, ApplicationID: request.Scope.ApplicationID,
		Kind: string(request.Scope.Kind), ExpectedRevision: request.ExpectedRevision, Original: request.Original,
		Request: request.Request, TargetUnitID: request.TargetUnitID, Originals: request.Originals, Message: request.Message,
	})
	return "document-ai:" + hash, err
}

// The retained bridge serializes the parsed documentScope fields before
// operation. Accept that exact ordering for legacy commands only. Go continues
// writing its original ordering so existing Go workers can verify their jobs.
func (request DocumentStartRequest) matchesReceipt(binding string) bool {
	current, err := request.operationHash()
	if err != nil {
		return false
	}
	if current == binding {
		return true
	}
	if request.TargetUnitID != "" || (request.Operation != "generate" && request.Operation != "refine") {
		return false
	}
	legacy, err := domain.CanonicalMobileJSONHash(struct {
		ProfileID        string              `json:"profileId"`
		ApplicationID    string              `json:"applicationId"`
		Kind             domain.DocumentKind `json:"kind"`
		ExpectedRevision string              `json:"expectedApplicationRevision"`
		Original         *DocumentOriginal   `json:"original"`
		Operation        string              `json:"operation"`
		Request          string              `json:"request,omitempty"`
	}{request.Scope.ProfileID, request.Scope.ApplicationID, request.Scope.Kind, request.ExpectedRevision, request.Original, request.Operation, request.Request})
	return err == nil && binding == "document-ai:"+legacy
}

// StartDocumentJob validates the command before committing its durable job,
// request and attempt. No work starts outside this transaction.
func (s *Store) StartDocumentJob(ctx context.Context, request DocumentStartRequest) (DocumentStartResult, error) {
	var result DocumentStartResult
	request.Request = documentTrim(request.Request)
	if !s.acceptsDocumentOwner(request.Scope.TokenID) {
		return result, ErrUnauthorized
	}
	if err := validateDocumentStart(request); err != nil {
		return result, err
	}
	isGenerate := request.Operation == "generate"
	writeEmail := request.Operation == string(DocumentWriteEmail)
	prepare := request.Operation == string(PrepareInterview)
	check := request.Operation == string(CheckRequirements)
	operation, err := request.operationHash()
	if err != nil {
		return result, err
	}
	key, err := domain.CanonicalMobileJSONHash([]string{"document-ai", request.Scope.TokenID, request.IdempotencyKey})
	if err != nil {
		return result, err
	}
	jobType := "write-document"
	if check {
		jobType = "check-requirements"
	} else if request.Message != nil {
		jobType = "write-message"
	} else if prepare {
		jobType = "prepare-interview"
	} else if writeEmail {
		jobType = "write-email"
	} else if !isGenerate {
		jobType = "refine"
	}
	err = s.documentAITransaction(ctx, request.Scope.Kind, DocumentOperation(request.Operation), func(tx *sql.Tx) error {
		if s.dialect == DialectPostgres {
			if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, key); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET id=id WHERE id=?`), request.Scope.ApplicationID); err != nil {
			return err
		}
		if err := s.requireWritableToken(ctx, tx, request.Scope.TokenID, request.Now); err != nil {
			return err
		}
		var appUpdated timestamp
		var profile sql.NullString
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT "updatedAt","profileId" FROM "Application" WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`), request.Scope.ApplicationID, request.Scope.ProfileID).
			Scan(&appUpdated, &profile)
		if err != nil {
			return notFoundOrWrap("application", err)
		}
		var existingKey, existingJob string
		err = tx.QueryRowContext(ctx, s.rebind(`SELECT operation,"resourceId" FROM "MobileRequest" WHERE "key"=? AND "tokenId"=?`), key, request.Scope.TokenID).Scan(&existingKey, &existingJob)
		if err == nil {
			if !request.matchesReceipt(existingKey) {
				return ErrConflict
			}
			var present bool
			if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "Job" WHERE id=? AND type=?)`), existingJob, jobType).Scan(&present); err != nil {
				return err
			}
			if !present {
				return ErrDocumentReplayExpired
			}
			result = DocumentStartResult{JobID: existingJob, Replayed: true, Operation: request.Operation}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		expected, _ := domain.ParseDocumentRevision(request.ExpectedRevision)
		if appUpdated.Time.UnixMilli() != expected.UnixMilli() {
			return ErrConflict
		}
		if !profile.Valid || profile.String != request.Scope.ProfileID {
			return ErrNotFound
		}
		var existingDoc string
		var existingRevision nullTimestamp
		var existingUnits, existingTrimmed jsonColumn
		var targetLabel any
		if !check && request.Message == nil && !prepare && request.Operation != "ask" && request.Operation != string(DocumentRefineSet) {
			docErr := tx.QueryRowContext(ctx, s.rebind(`SELECT id,"updatedAt",units,trimmed FROM "Document" WHERE "applicationId"=? AND kind=?`), request.Scope.ApplicationID, string(request.Scope.Kind)).Scan(&existingDoc, &existingRevision, &existingUnits, &existingTrimmed)
			if docErr != nil && !errors.Is(docErr, sql.ErrNoRows) {
				return docErr
			}
			if request.Scope.Kind == domain.DocumentKindEmail {
				if err := s.checkEmailDraft(ctx, tx, request.Scope); err != nil {
					return err
				}
			}
			if isGenerate || writeEmail && request.Original == nil {
				if request.Original != nil || docErr == nil {
					return ErrConflict
				}
			} else {
				parts := rewriteUnits(existingUnits.Raw)
				if request.Original == nil || docErr != nil || existingDoc != request.Original.ID || parts == nil {
					return ErrConflict
				}
				if request.Scope.Kind == domain.DocumentKindEmail && (!editableEmail(parts) || !validEmailTrimmed(existingTrimmed)) {
					return ErrConflict
				}
				originalRevision, _ := domain.ParseDocumentRevision(request.Original.Revision)
				if !existingRevision.Valid || existingRevision.Time.UnixMilli() != originalRevision.UnixMilli() {
					return ErrConflict
				}
				if request.TargetUnitID != "" {
					unit, ok := refinementTarget(existingUnits.Raw, request.TargetUnitID)
					if !ok {
						return ErrConflict
					}
					targetLabel = unit.Label
				}
			}
		}
		var hasPending bool
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "MobileRegenerationAttempt" WHERE "applicationId"=? AND "supersededAt" IS NULL AND phase<>'SUCCEEDED' LIMIT 1)`), request.Scope.ApplicationID).Scan(&hasPending); err != nil {
			return err
		}
		if hasPending {
			return ErrConflict
		}
		if err := s.checkOtherWriters(ctx, tx, request.Scope.ApplicationID, "", false); err != nil {
			return err
		}
		whole, err := s.lockUnitCurrent(ctx, tx, request.Scope.ApplicationID, "DOCUMENT_AI", "application")
		if err != nil {
			return err
		}
		jobID, err := randomid.New(documentJobPrefix(request.Scope))
		if err != nil {
			return err
		}
		mobile := documentMobileScope{
			TokenID: request.Scope.TokenID, ProfileID: request.Scope.ProfileID,
			ApplicationID: request.Scope.ApplicationID, Kind: request.Scope.Kind,
			ExpectedRevision: request.ExpectedRevision, Original: request.Original,
		}
		input := documentJobInput{
			WebBinding:    s.webDocumentBinding(request.Scope.TokenID, jobID),
			ApplicationID: request.Scope.ApplicationID,
			Source:        documentSource{ProfileID: request.Scope.ProfileID, Revision: documentRevisionUTC(appUpdated.Time)},
			MobileScope:   mobile,
		}
		if check {
			var source ScoreSource
			source, input.RequirementsHash, err = s.requirementSource(ctx, tx, request.Scope)
			if err != nil {
				return err
			}
			if s.requirementScorerReady == nil || !s.requirementScorerReady(source.requirementSettings) {
				return ErrConflict
			}
		} else if request.Message != nil {
			m, err := s.messageInputs(ctx, tx, request.Scope, request.Message, request.Now)
			if err != nil {
				return err
			}
			input.Message = request.Message
			input.Kind = domain.DocumentKind(request.Message.Kind)
			input.MessageHash, err = domain.CanonicalMobileJSONHash(m)
			if err != nil {
				return err
			}
		} else if prepare {
			round, err := s.preparationRound(ctx, tx, request.Scope, request.Original)
			if err != nil {
				return err
			}
			input.InterviewID = round.ID
			input.InterviewHash, err = domain.CanonicalMobileJSONHash(round)
			if err != nil {
				return err
			}
		} else if isGenerate || writeEmail {
			input.Kind = request.Scope.Kind
			if writeEmail {
				email, err := s.emailInputs(ctx, tx, request.Scope)
				if err != nil {
					return err
				}
				input.EmailHash, err = email.hash(existingUnits.Raw)
				if err != nil {
					return err
				}
			}
		} else {
			if request.TargetUnitID != "" {
				input.Target = &refinedReference{Document: request.Scope.Kind, UnitID: request.TargetUnitID}
			}
			input.Request = request.Request
			input.Viewing = request.Scope.Kind
			input.Mode = "change"
			if request.Operation == string(DocumentRefineSet) {
				input.Viewing = ""
				input.Originals = request.Originals
				_, input.DocumentsHash, err = s.documentSetInputs(ctx, tx, request.Scope, input.Originals)
				if err != nil {
					return err
				}
			} else if request.Operation == "ask" {
				input.Viewing = ""
				input.Mode = "ask"
			}
			input.MessageID, err = randomid.New("chat_")
			if err != nil {
				return err
			}
			stamp, err := s.nextChatTime(ctx, tx, request.Scope.ApplicationID, request.Now)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "ChatMessage" (id,"applicationId",role,text,"targetUnit","createdAt") VALUES (?,?,'USER',?,?,?)`), input.MessageID, request.Scope.ApplicationID, request.Request, targetLabel, timestampArg(s.dialect, stamp)); err != nil {
				return err
			}
			if input.Mode == "ask" || input.Originals != nil {
				_, input.HistoryHash, err = s.questionHistory(ctx, tx, input)
				if err != nil {
					return err
				}
			}
		}
		raw, err := json.Marshal(input)
		if err != nil {
			return err
		}
		jobKey := "document:" + request.Scope.ApplicationID + ":" + string(request.Scope.Kind)
		if check {
			jobKey = "check-requirements:" + request.Scope.ApplicationID
		} else if request.Message != nil {
			jobKey = "message:" + request.Scope.ApplicationID
		} else if prepare {
			jobKey = "prepare:" + request.Scope.ApplicationID
		} else if writeEmail {
			jobKey = "email:" + request.Scope.ApplicationID
		} else if !isGenerate {
			jobKey = "refine:" + request.Scope.ApplicationID
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "Job" (id,type,"key","applicationId",input,status,"createdAt","updatedAt")
			VALUES (?,?,?,?,?,'QUEUED',?,?)`), jobID, jobType, jobKey, request.Scope.ApplicationID, string(raw), timestampArg(s.dialect, request.Now), timestampArg(s.dialect, request.Now)); err != nil {
			return err
		}
		if err := allocateUnitAttempt(ctx, s, tx, request.Scope.ApplicationID, "DOCUMENT_AI", "application", jobID, whole, request.Now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt") VALUES (?,?,?,?,?)`), key, request.Scope.TokenID, operation, jobID, timestampArg(s.dialect, request.Now)); err != nil {
			return err
		}
		if err := s.registerGoExecution(ctx, tx, jobID, request.Now); err != nil {
			return err
		}
		result = DocumentStartResult{JobID: jobID, Created: true, Status: "QUEUED", Operation: request.Operation}
		return nil
	})
	if result.Replayed && err == nil {
		replayScope := request.Scope
		replayScope.JobID = result.JobID
		result.Status, err = s.DocumentAIStatus(ctx, replayScope, request.Now)
	}
	return result, err
}

type documentCommandInput struct {
	Message          *MessageCommand   `json:"message,omitempty"`
	Operation        string            `json:"operation"`
	ProfileID        string            `json:"profileId"`
	ApplicationID    string            `json:"applicationId"`
	Kind             string            `json:"kind"`
	ExpectedRevision string            `json:"expectedApplicationRevision"`
	Original         *DocumentOriginal `json:"original"`
	Request          string            `json:"request,omitempty"`
	TargetUnitID     string            `json:"targetUnitId,omitempty"`
	Originals        DocumentSet       `json:"originals,omitempty"`
}

type documentSource struct {
	ProfileID string `json:"profileId"`
	Revision  string `json:"revision"`
}

type documentMobileScope struct {
	TokenID          string              `json:"tokenId"`
	ProfileID        string              `json:"profileId"`
	ApplicationID    string              `json:"applicationId"`
	Kind             domain.DocumentKind `json:"kind"`
	ExpectedRevision string              `json:"expectedApplicationRevision"`
	Original         *DocumentOriginal   `json:"original"`
}

type documentJobInput struct {
	RequirementsHash string              `json:"requirementsHash,omitempty"`
	Message          *MessageCommand     `json:"message,omitempty"`
	MessageHash      string              `json:"messageHash,omitempty"`
	ApplicationID    string              `json:"applicationId"`
	Kind             domain.DocumentKind `json:"kind,omitempty"`
	Source           documentSource      `json:"source,omitempty"`
	MobileScope      documentMobileScope `json:"mobileScope"`
	Request          string              `json:"request,omitempty"`
	Viewing          domain.DocumentKind `json:"viewing,omitempty"`
	Target           *refinedReference   `json:"target,omitempty"`
	Mode             string              `json:"mode,omitempty"`
	MessageID        string              `json:"messageId,omitempty"`
	HistoryHash      string              `json:"historyHash,omitempty"`
	EmailHash        string              `json:"emailHash,omitempty"`
	Originals        DocumentSet         `json:"originals,omitempty"`
	DocumentsHash    string              `json:"documentsHash,omitempty"`
	WebBinding       string              `json:"webBinding,omitempty"`
	InterviewID      string              `json:"interviewId,omitempty"`
	InterviewHash    string              `json:"interviewHash,omitempty"`
}

func documentRevisionUTC(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000Z")
}

func validateDocumentStart(r DocumentStartRequest) error {
	if (r.Operation == string(WriteMessage)) != (r.Message != nil) {
		return ErrValidation
	}
	if r.Operation != string(CheckRequirements) && r.Message == nil && r.Operation != "generate" && r.Operation != "refine" && r.Operation != "ask" && r.Operation != string(DocumentWriteEmail) && r.Operation != string(DocumentRefineSet) && r.Operation != string(PrepareInterview) {
		return ErrValidation
	}
	if r.Scope.JobID != "" || !validStoredID(r.Scope.ApplicationID, 100) || !validStoredID(r.Scope.ProfileID, 100) || !validStoredID(r.Scope.TokenID, 100) {
		return ErrValidation
	}
	if r.Operation != string(DocumentRefineSet) && r.Originals != nil {
		return ErrValidation
	}
	if r.Operation == string(CheckRequirements) {
		rev, err := domain.ParseDocumentRevision(r.ExpectedRevision)
		if err != nil || rev.Nanosecond()%int(time.Millisecond) != 0 || r.Scope.Kind != RequirementsScope || r.Original != nil || r.TargetUnitID != "" || r.Request != "" {
			return ErrValidation
		}
	} else if r.Message != nil {
		if !r.Message.valid() || r.Scope.Kind != MessageScope || r.Original != nil || r.Request != "" || r.TargetUnitID != "" {
			return ErrValidation
		}
	} else if r.Operation == string(PrepareInterview) {
		rev, err := domain.ParseDocumentRevision(r.ExpectedRevision)
		if err != nil || rev.Nanosecond()%int(time.Millisecond) != 0 || r.Scope.Kind != InterviewScope || r.TargetUnitID != "" || r.Request != "" {
			return ErrValidation
		}
		if r.Original != nil {
			if _, err := domain.ParseDocumentRevision(r.Original.Revision); err != nil || !validStoredID(r.Original.ID, 100) {
				return ErrValidation
			}
		}
	} else if r.Operation == string(DocumentRefineSet) {
		if r.Scope.Kind != DocumentSetScope || !r.Originals.valid() || r.TargetUnitID != "" || r.Original != nil || documentTrim(r.Request) == "" || utf16Units(r.Request) > 2000 || containsNUL(r.Request) {
			return ErrValidation
		}
	} else if r.Operation == string(DocumentWriteEmail) {
		if r.Scope.Kind != domain.DocumentKindEmail || r.Request != "" || r.TargetUnitID != "" {
			return ErrValidation
		}
		if r.Original != nil {
			if _, err := domain.ParseDocumentRevision(r.Original.Revision); err != nil || !validStoredID(r.Original.ID, 100) {
				return ErrValidation
			}
		}
	} else if r.Operation == "ask" {
		if r.Scope.Kind != QuestionScope || r.TargetUnitID != "" || r.Original != nil || documentTrim(r.Request) == "" || utf16Units(r.Request) > 2000 || containsNUL(r.Request) {
			return ErrValidation
		}
	} else if r.Scope.Kind == domain.DocumentKindEmail {
		if r.Operation != "refine" || r.TargetUnitID != "" && !emailPart(r.TargetUnitID) {
			return ErrValidation
		}
	} else if r.Scope.Kind != domain.DocumentKindResume && r.Scope.Kind != domain.DocumentKindCoverLetter {
		return ErrValidation
	}
	if _, err := domain.ParseDocumentRevision(r.ExpectedRevision); err != nil {
		return ErrValidation
	}
	if r.IdempotencyKey == "" || !utf8.ValidString(r.IdempotencyKey) || len(r.IdempotencyKey) < 16 || len(r.IdempotencyKey) > 128 {
		return ErrValidation
	}
	for _, ch := range r.IdempotencyKey {
		if ch < 0x21 || ch > 0x7e {
			return ErrValidation
		}
	}
	if r.Operation == "refine" {
		if r.TargetUnitID != "" && !EditableRefinementUnit(r.TargetUnitID) {
			return ErrValidation
		}
		if r.Original == nil || !validStoredID(r.Original.ID, 100) || utf16Units(r.Request) == 0 || utf16Units(r.Request) > 2000 || containsNUL(r.Request) {
			return ErrValidation
		}
		if _, err := domain.ParseDocumentRevision(r.Original.Revision); err != nil {
			return ErrValidation
		}
	} else if r.Operation == "generate" && (r.Original != nil || r.Request != "" || r.TargetUnitID != "") {
		return ErrValidation
	}
	return nil
}

func validStoredID(value string, limit int) bool {
	return value != "" && validRegenerationID(value, limit)
}

func utf16Units(value string) int { return len(utf16.Encode([]rune(value))) }
func containsNUL(value string) bool {
	for _, ch := range value {
		if ch == 0 {
			return true
		}
	}
	return false
}
