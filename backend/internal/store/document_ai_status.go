package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Whole-document work can start with no document. Its attempt phase, not
// Job.status or the current document revision, records the durable outcome.
func (s *Store) DocumentAIStatus(ctx context.Context, scope domain.DocumentJobScope, now time.Time) (string, error) {
	if !s.acceptsDocumentOwner(scope.TokenID) {
		return "", ErrUnauthorized
	}
	if scope.Kind == RequirementsScope {
		if !s.requirements || !requirementJob(scope.JobID) {
			return "", ErrNotFound
		}
	} else if scope.Kind == MessageScope {
		if !s.messageWriting || !messageJob(scope.JobID) {
			return "", ErrNotFound
		}
	} else if scope.Kind == InterviewScope {
		if !s.interviewPreparation || !isPreparationID(scope.JobID) {
			return "", ErrNotFound
		}
	} else if scope.Kind == domain.DocumentKindEmail {
		if !emailJob(scope.JobID) {
			return "", ErrNotFound
		}
	} else if scope.Kind == DocumentSetScope {
		if !documentSetJob(scope.JobID) || !s.documentSetRefinement {
			return "", ErrNotFound
		}
	} else if scope.Kind != domain.DocumentKindResume && scope.Kind != domain.DocumentKindCoverLetter && scope.Kind != QuestionScope {
		return "", ErrNotFound
	}
	var phase sql.NullString
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, scope.TokenID, now, false); err != nil {
			return err
		}
		var input jsonColumn
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT j.input,m.phase FROM "Job" j
			JOIN "Application" a ON a.id=j."applicationId"
			LEFT JOIN "MobileRegenerationAttempt" m ON m."jobId"=j.id AND m."applicationId"=a.id
				AND m.kind='DOCUMENT_AI' AND m."unitId"='application'
			WHERE j.id=? AND j.type IN `+documentJobTypes+` AND a.id=? AND a."profileId"=?
				AND a."archivedAt" IS NULL AND a."awaitingReview"=false`+enabledDocumentJobs),
			scope.JobID, scope.ApplicationID, scope.ProfileID, s.webDocumentFingerprint != "", s.emailRefinement, s.emailWriting, s.documentSetRefinement, s.interviewPreparation, s.messageWriting, s.requirements).Scan(&input, &phase)
		if err != nil {
			return notFoundOrWrap("document job", err)
		}
		if !matchesDocumentJob(input.Raw, scope) || !s.matchesDocumentBinding(input.Raw, scope.TokenID, scope.JobID) {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return documentAIPhase(phase.String), nil
}

// DocumentAIReceipt recovers a lost start acknowledgement. Verify the original
// command against the saved job in the same snapshot as the attempt. A missing
// receipt never authorizes issuing a replacement command.
func (s *Store) DocumentAIReceipt(ctx context.Context, scope domain.DocumentJobScope, key string, now time.Time) (DocumentStartResult, error) {
	var result DocumentStartResult
	if !s.acceptsDocumentOwner(scope.TokenID) {
		return result, ErrUnauthorized
	}
	digest, err := domain.CanonicalMobileJSONHash([]string{"document-ai", scope.TokenID, key})
	if err != nil {
		return result, err
	}
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, scope.TokenID, now, false); err != nil {
			return err
		}
		var id, jobType, binding string
		var raw jsonColumn
		var phase sql.NullString
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT j.id,j.type,j.input,r.operation,m.phase
			FROM "MobileRequest" r JOIN "Job" j ON j.id=r."resourceId"
			JOIN "Application" a ON a.id=j."applicationId"
			LEFT JOIN "MobileRegenerationAttempt" m ON m."jobId"=j.id AND m."applicationId"=a.id
				AND m.kind='DOCUMENT_AI' AND m."unitId"='application'
			WHERE r."key"=? AND r."tokenId"=? AND j.type IN `+documentJobTypes+`
				AND a.id=? AND a."profileId"=? AND a."archivedAt" IS NULL AND a."awaitingReview"=false`+enabledDocumentJobs),
			digest, scope.TokenID, scope.ApplicationID, scope.ProfileID, s.webDocumentFingerprint != "", s.emailRefinement, s.emailWriting, s.documentSetRefinement, s.interviewPreparation, s.messageWriting, s.requirements).Scan(&id, &jobType, &raw, &binding, &phase)
		if err != nil {
			return notFoundOrWrap("document receipt", err)
		}
		var saved documentJobInput
		if scope.Kind == domain.DocumentKindEmail && !emailJob(id) {
			return ErrNotFound
		}
		if !matchesDocumentJob(raw.Raw, scope) || json.Unmarshal(raw.Raw, &saved) != nil || saved.WebBinding != s.webDocumentBinding(scope.TokenID, id) || saved.ApplicationID != scope.ApplicationID || saved.Source.ProfileID != scope.ProfileID {
			return ErrNotFound
		}
		request := DocumentStartRequest{Scope: scope, Operation: "generate", IdempotencyKey: key,
			ExpectedRevision: saved.MobileScope.ExpectedRevision, Original: saved.MobileScope.Original, Request: saved.Request}
		if scope.Kind == RequirementsScope || jobType == "check-requirements" {
			if !s.requirements || jobType != "check-requirements" || !saved.validRequirements(id) {
				return ErrNotFound
			}
			request.Operation = string(CheckRequirements)
		} else if scope.Kind == MessageScope || jobType == "write-message" {
			if !s.messageWriting || jobType != "write-message" || !saved.validMessage(id) {
				return ErrNotFound
			}
			request.Operation = string(WriteMessage)
			request.Message = saved.Message
		} else if scope.Kind == InterviewScope || jobType == "prepare-interview" {
			if !s.interviewPreparation || jobType != "prepare-interview" || !saved.validPreparation(id) {
				return ErrNotFound
			}
			request.Operation = string(PrepareInterview)
		} else if scope.Kind == DocumentSetScope {
			if !s.documentSetRefinement || !documentSetJob(id) || jobType != "refine" || !saved.validDocumentSet() {
				return ErrNotFound
			}
			request.Operation = string(DocumentRefineSet)
			request.Originals = saved.Originals
		} else if jobType == "write-email" {
			if saved.Kind != scope.Kind || saved.Target != nil || saved.EmailHash == "" || saved.Mode != "" || saved.Viewing != "" || saved.MessageID != "" {
				return ErrNotFound
			}
			request.Operation = string(DocumentWriteEmail)
		} else if jobType == "refine" && scope.Kind == QuestionScope {
			if saved.Mode != "ask" || saved.Target != nil || saved.Viewing != "" {
				return ErrNotFound
			}
			request.Operation = "ask"
		} else if jobType == "refine" {
			if saved.Viewing != scope.Kind || saved.Mode != "change" {
				return ErrNotFound
			}
			request.Operation = "refine"
			if saved.Target != nil {
				if saved.Target.Document != scope.Kind || saved.Target.UnitID == "" {
					return ErrNotFound
				}
				request.TargetUnitID = saved.Target.UnitID
			}
		} else if saved.Kind != scope.Kind || saved.Target != nil {
			return ErrNotFound
		}
		if validateDocumentStart(request) != nil {
			return ErrNotFound
		}
		if !request.matchesReceipt(binding) {
			return ErrNotFound
		}
		result = DocumentStartResult{JobID: id, Status: documentAIPhase(phase.String)}
		return nil
	})
	if err != nil {
		return DocumentStartResult{}, err
	}
	return result, nil
}

func documentAIPhase(phase string) string {
	switch phase {
	case "SUCCEEDED":
		return "DONE"
	case "FAILED_PRE_PROVIDER":
		return "FAILED"
	case "QUEUED":
		return "QUEUED"
	case "PREPARING", "PROVIDER_STARTED":
		return "RUNNING"
	default:
		return "UNKNOWN"
	}
}

func (s *Store) matchesDocumentBinding(raw []byte, token, job string) bool {
	var input struct {
		WebBinding string `json:"webBinding"`
	}
	return json.Unmarshal(raw, &input) == nil && input.WebBinding == s.webDocumentBinding(token, job)
}

// Match documentScope's strict keys, including the required nullable original.
func matchesDocumentJob(raw []byte, scope domain.DocumentJobScope) bool {
	var input domain.JSONObject
	if json.Unmarshal(raw, &input) != nil {
		return false
	}
	var fields domain.JSONObject
	if json.Unmarshal(input["mobileScope"], &fields) != nil || len(fields) != 6 {
		return false
	}
	for key, want := range map[string]string{"tokenId": scope.TokenID, "applicationId": scope.ApplicationID, "profileId": scope.ProfileID, "kind": string(scope.Kind)} {
		value, ok := regenerationStringField(fields, key)
		if !ok || !validRegenerationID(value, 100) || value != want {
			return false
		}
	}
	revision, _ := regenerationStringField(fields, "expectedApplicationRevision")
	if _, err := domain.ParseDocumentRevision(revision); err != nil {
		return false
	}
	original := fields["original"]
	if string(original) == "null" {
		return true
	}
	var doc domain.JSONObject
	if json.Unmarshal(original, &doc) != nil || len(doc) != 2 {
		return false
	}
	id, _ := regenerationStringField(doc, "id")
	rev, _ := regenerationStringField(doc, "revision")
	_, err := domain.ParseDocumentRevision(rev)
	return validRegenerationID(id, 100) && err == nil
}
