package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Whole-document work can start with no document. Its attempt phase, not
// Job.status or the current document revision, records the durable outcome.
func (s *Store) DocumentAIStatus(ctx context.Context, scope domain.DocumentJobScope, now time.Time) (string, error) {
	if scope.TokenID == "" || strings.HasPrefix(scope.TokenID, "web_") {
		return "", ErrUnauthorized
	}
	if scope.Kind != domain.DocumentKindResume && scope.Kind != domain.DocumentKindCoverLetter {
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
			WHERE j.id=? AND j.type IN ('write-document','refine') AND a.id=? AND a."profileId"=?
				AND a."archivedAt" IS NULL AND a."awaitingReview"=false`),
			scope.JobID, scope.ApplicationID, scope.ProfileID).Scan(&input, &phase)
		if err != nil {
			return notFoundOrWrap("document job", err)
		}
		if !matchesDocumentJob(input.Raw, scope) {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	switch phase.String {
	case "SUCCEEDED":
		return "DONE", nil
	case "FAILED_PRE_PROVIDER":
		return "FAILED", nil
	case "QUEUED":
		return "QUEUED", nil
	case "PREPARING", "PROVIDER_STARTED":
		return "RUNNING", nil
	default:
		return "UNKNOWN", nil
	}
}

// Match documentScope's strict keys, including the required nullable original.
func matchesDocumentJob(raw []byte, scope domain.DocumentJobScope) bool {
	var input map[string]json.RawMessage
	if json.Unmarshal(raw, &input) != nil {
		return false
	}
	var fields map[string]json.RawMessage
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
	var doc map[string]json.RawMessage
	if json.Unmarshal(original, &doc) != nil || len(doc) != 2 {
		return false
	}
	id, _ := regenerationStringField(doc, "id")
	rev, _ := regenerationStringField(doc, "revision")
	_, err := domain.ParseDocumentRevision(rev)
	return validRegenerationID(id, 100) && err == nil
}
