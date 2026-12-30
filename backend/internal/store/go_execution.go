package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Legacy batch writers do not have mobile attempts. Check active jobs at
// submission, dispatch and commit. Independent units may run concurrently.
func (s *Store) checkOtherWriters(ctx context.Context, tx *sql.Tx, app, job string, unit bool) error {
	var active bool
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "Job"
		WHERE "applicationId"=? AND id<>? AND status IN ('QUEUED','RUNNING')
		AND (type IN ('write-documents','write-document','write-email','refine') OR (type='regenerate-unit' AND NOT ?)))`),
		app, job, unit).Scan(&active); err != nil {
		return err
	}
	if active {
		return ErrLegacyExecution
	}
	return nil
}

// StopGoJob is shared by unit and document workers. It only targets jobs in
// the explicit Go registry; raw provider errors never reach these records.
func (s *Store) StopGoJob(ctx context.Context, jobID, expectedStatus string, now time.Time) (bool, error) {
	var stopped bool
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		stopped = false
		if expectedStatus != "QUEUED" && expectedStatus != "RUNNING" {
			return ErrValidation
		}
		var owned bool
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "GoJobExecution" g
			JOIN "Job" j ON j.id=g."jobId"
			JOIN "MobileRegenerationAttempt" a ON a."jobId"=j.id AND a."applicationId"=j."applicationId"
			WHERE j.id=? AND ((j.type='regenerate-unit' AND a.kind IN ('RESUME','COVER_LETTER'))
				OR (j.type IN ('write-document','write-email','refine','prepare-interview','write-message') AND a.kind='DOCUMENT_AI' AND a."unitId"='application'))
			AND a."supersededAt" IS NULL AND (? OR (a.phase='QUEUED' AND a."providerStarted"=false)))`),
			jobID, expectedStatus == "RUNNING").Scan(&owned); err != nil {
			return err
		}
		if !owned {
			return nil
		}
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET status='FAILED',error=?,"finishedAt"=?,"updatedAt"=?
			WHERE id=? AND status=?`), rewriteInterrupted, timestampArg(s.dialect, now), timestampArg(s.dialect, now), jobID, expectedStatus)); err != nil {
			if errors.Is(err, ErrConflict) {
				return nil
			}
			return err
		}
		var phase string
		var revision int64
		if err := tx.QueryRowContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt" SET phase=phase
			WHERE "jobId"=? AND "supersededAt" IS NULL RETURNING phase,"attemptRevision"`), jobID).Scan(&phase, &revision); err != nil {
			return err
		}
		before := (phase == "QUEUED" && expectedStatus == "QUEUED") || (phase == "PREPARING" && expectedStatus == "RUNNING")
		target := "FAILED_PRE_PROVIDER"
		if !before {
			target = "QUARANTINED"
		}
		stamp := now.UTC().Format("2006-01-02T15:04:05.000Z")
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRegenerationAttempt" SET phase=?, "finishedAt"=?
			WHERE "jobId"=? AND "attemptRevision"=? AND "supersededAt" IS NULL
			AND phase=? AND phase IN ('QUEUED','PREPARING','PROVIDER_STARTED','COMMITTED')`), target, stamp, jobID, revision, phase)); err != nil {
			return err
		}
		if before {
			if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Job" SET error=? WHERE id=? AND status='FAILED'`), preProviderError, jobID); err != nil {
				return err
			}
		}
		stopped = true
		return nil
	})
	return stopped, err
}

func (s *Store) StopUnit(ctx context.Context, jobID, expectedStatus string, now time.Time) (bool, error) {
	var kind string
	if err := s.db.QueryRowContext(ctx, s.rebind(`SELECT type FROM "Job" WHERE id=?`), jobID).Scan(&kind); err != nil {
		return false, err
	}
	if kind != domain.UnitRegenerationJobType {
		return false, nil
	}
	return s.StopGoJob(ctx, jobID, expectedStatus, now)
}

// RecoverGoJobs classifies active Go-owned work without adopting uncategorized
// legacy jobs. Work never marked as QUEUED has an unknown durable outcome.
func (s *Store) RecoverGoJobs(ctx context.Context, now time.Time, units, documents bool) error {
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT j.id,j.status FROM "GoJobExecution" g
		JOIN "Job" j ON j.id=g."jobId" WHERE j.status='RUNNING'
		AND ((? AND j.type='regenerate-unit') OR (? AND j.type IN ('write-document','write-email','refine','prepare-interview','write-message')))
		`+enabledDocumentJobs+` AND EXISTS (SELECT 1 FROM "MobileRegenerationAttempt" a WHERE a."jobId"=j.id AND a."supersededAt" IS NULL)`),
		units, documents, s.webDocumentFingerprint != "", s.emailRefinement, s.emailWriting, s.documentSetRefinement, s.interviewPreparation, s.messageWriting)
	if err != nil {
		return err
	}
	var jobs []struct{ id, status string }
	for rows.Next() {
		var job struct{ id, status string }
		if err := rows.Scan(&job.id, &job.status); err != nil {
			rows.Close()
			return err
		}
		jobs = append(jobs, job)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, job := range jobs {
		if job.status == "RUNNING" {
			stopped, err := s.StopGoJob(ctx, job.id, job.status, now)
			if err != nil {
				return err
			}
			if !stopped {
				return ErrConflict
			}
		}
	}
	return nil
}

func (s *Store) RecoverGoUnits(ctx context.Context, now time.Time) error {
	return s.RecoverGoJobs(ctx, now, true, false)
}
