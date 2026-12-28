package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// StopGoJob is shared by unit and document workers. It only targets jobs in
// the explicit Go registry; raw provider errors never reach these records.
func (s *Store) StopGoJob(ctx context.Context, jobID, expectedStatus string, now time.Time) (bool, error) {
	var stopped bool
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if expectedStatus != "QUEUED" && expectedStatus != "RUNNING" {
			return ErrValidation
		}
		var owned bool
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "GoJobExecution" WHERE "jobId"=?)`), jobID).Scan(&owned); err != nil {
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
		before := phase == "QUEUED" || (phase == "PREPARING" && expectedStatus == "RUNNING")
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
		AND ((? AND j.type='regenerate-unit') OR (? AND j.type IN ('write-document','refine')))
		AND EXISTS (SELECT 1 FROM "MobileRegenerationAttempt" a WHERE a."jobId"=j.id AND a."supersededAt" IS NULL)`), units, documents)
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
