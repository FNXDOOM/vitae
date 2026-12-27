package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const rewriteInterrupted = "Vitae restarted while this mobile rewrite was running, so its outcome is unknown. Check the document before making another change."

var ErrRewriteResult = errors.New("invalid stored unit rewrite result")

// Read the ownership chain and the current document/version in one snapshot.
// A read-only pairing can still reconcile a job it previously started.
func (s *Store) UnitRegenerationStatus(ctx context.Context, scope domain.UnitRegenerationScope, now time.Time) (domain.UnitRegenerationStatus, error) {
	var out domain.UnitRegenerationStatus
	if scope.TokenID == "" || strings.HasPrefix(scope.TokenID, "web_") {
		return out, ErrUnauthorized
	}
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, scope.TokenID, now, false); err != nil {
			return err
		}
		if err := s.verifyUnitRegeneration(ctx, tx, scope); err != nil {
			return err
		}
		var job, doc timestamp
		var latest nullTimestamp
		var step, failure, version sql.NullString
		var result jsonColumn
		var status string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT j.status,j.step,j.error,j.result,j."updatedAt",d."updatedAt",v.id,v."createdAt"
			FROM "Job" j JOIN "Document" d ON d."applicationId"=j."applicationId" AND d.kind=?
			LEFT JOIN "DocumentVersion" v ON v."documentId"=d.id
			WHERE j.id=? ORDER BY v."createdAt" DESC LIMIT 1`), string(scope.Kind), scope.JobID).
			Scan(&status, &step, &failure, &result, &job, &doc, &version, &latest)
		if err != nil {
			return notFoundOrWrap("unit rewrite status", err)
		}
		out = domain.UnitRegenerationStatus{Status: status, JobRevision: job.Time, DocumentRevision: doc.Time,
			LatestVersionID: version.String, LatestVersionTime: latest.Time}
		if version.Valid && (version.String == "" || !latest.Valid) {
			return ErrRewriteResult
		}
		// The unit runner only emits this fixed step. Never echo free-form text.
		if step.String == "Rewriting" {
			out.Step = &step.String
		}
		if failure.String == rewriteInterrupted {
			out.OutcomeUnknown = true
			out.Failure = &failure.String
		} else if status == "FAILED" {
			message := "The regeneration failed."
			out.Failure = &message
		}
		if result.Valid && !bytes.Equal(bytes.TrimSpace(result.Raw), []byte("null")) {
			outcome, ok := domain.UnitRewriteOutcome(result.Raw)
			if !ok || status != "DONE" {
				return ErrRewriteResult
			}
			out.Outcome = &outcome
		} else if status == "DONE" {
			return ErrRewriteResult
		}
		return nil
	})
	if err != nil {
		return domain.UnitRegenerationStatus{}, err
	}
	return out, nil
}
