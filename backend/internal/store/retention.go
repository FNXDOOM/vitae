package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

// RetentionCounts contains only committed totals. Never log job inputs or keys.
type RetentionCounts struct {
	Jobs                       int
	Sessions, Receipts, Pastes int64
	Deliveries                 int64
}

// SweepNotificationHistory protects the newest 200 rows across all channels.
// An ambiguous external outcome must survive even after its edit guard expires.
func (s *Store) SweepNotificationHistory(ctx context.Context, now time.Time) (RetentionCounts, error) {
	created, _ := s.retentionTime(`"createdAt"`, now)
	var count int64
	err := s.applicationTransactionWithLocks(ctx, s.notificationLocks, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM "NotificationDelivery" WHERE id IN (
			SELECT id FROM "NotificationDelivery"
			WHERE (status='SENT' OR (status='FAILED' AND COALESCE(error,'')<>?))
			AND `+created+` IS NOT NULL AND id NOT IN (
				SELECT id FROM "NotificationDelivery" ORDER BY `+created+` DESC,id DESC LIMIT 200
			) ORDER BY `+created+`,id LIMIT 100
		)`), deliveryUnknown)
		if err != nil {
			return err
		}
		count, err = result.RowsAffected()
		return err
	})
	if err != nil {
		return RetentionCounts{}, err
	}
	return RetentionCounts{Deliveries: count}, nil
}

// SQLite installations may contain Prisma epoch milliseconds and ISO strings
// with different offsets. Comparing those values as text can erase fresh data.
func (s *Store) retentionTime(column string, at time.Time) (string, any) {
	if s.dialect == DialectSQLite {
		return `CASE WHEN typeof(` + column + `) IN ('integer','real') THEN ` + column +
			` ELSE round(unixepoch(` + column + `,'subsec')*1000) END`, at.UnixMilli()
	}
	return column, timestampArg(s.dialect, at)
}

// SweepRetention removes one bounded batch. A failed attempt rolls back both
// the deletion and any legacy execution markers created by this pass.
func (s *Store) SweepRetention(ctx context.Context, now time.Time) (RetentionCounts, error) {
	var result RetentionCounts
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		result = RetentionCounts{}
		var setting string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM "Setting" WHERE "key"='jobRetentionHours'),'24')`).Scan(&setting); err != nil {
			return err
		}
		hours, _ := strconv.ParseFloat(strings.TrimSpace(setting), 64)
		switch hours {
		case 1, 24, 168, 720:
		default:
			hours = 24
		}
		var err error
		result.Jobs, err = s.sweepJobs(ctx, tx, now, now.Add(-time.Duration(hours)*time.Hour))
		if err != nil {
			return err
		}
		expiry, at := s.retentionTime(`"expiresAt"`, now)
		for _, step := range []struct {
			query string
			args  []any
			count *int64
		}{
			{`DELETE FROM "ClaudePaste" WHERE id IN (SELECT id FROM "ClaudePaste" WHERE ` + expiry + `<=? LIMIT 500)`, []any{at}, &result.Pastes},
			{`DELETE FROM "GoWebSession" WHERE id IN (SELECT id FROM "GoWebSession" WHERE ` + expiry + `<=? LIMIT 500)`, []any{at}, &result.Sessions},
			{sweepReceipts, nil, &result.Receipts},
		} {
			res, err := tx.ExecContext(ctx, s.rebind(step.query), step.args...)
			if err != nil {
				return err
			}
			if *step.count, err = res.RowsAffected(); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return RetentionCounts{}, err
	}
	return result, nil
}

// A personal token can be renewed. Retain its bindings until the row disappears.
// Unknown operation types and incomplete attempts are never eligible.
const sweepReceipts = `DELETE FROM "MobileRequest" WHERE "key" IN (
	SELECT r."key" FROM "MobileRequest" r
	WHERE NOT EXISTS (SELECT 1 FROM "PersonalToken" t WHERE t.id=r."tokenId")
	  AND NOT EXISTS (SELECT 1 FROM "GoWebSession" w WHERE w.id=r."tokenId")
	  AND (substr(r.operation,1,length('document-change:'))='document-change:'
	    OR ((substr(r.operation,1,length('regenerate-unit:'))='regenerate-unit:'
	      OR substr(r.operation,1,length('document-ai:'))='document-ai:'
	      OR substr(r.operation,1,length('portal-search:'))='portal-search:'
	      OR substr(r.operation,1,length('position-score:'))='position-score:'
	      OR r.operation IN ('score:done','prepare:done'))
	      AND NOT EXISTS (SELECT 1 FROM "Job" j WHERE j.id=r."resourceId")))
	LIMIT 500)`

const legacyUnknownOutcome = "Vitae restarted while this mobile rewrite was running, so its outcome is unknown. Check the document before making another change."

type expiredExecution struct {
	job, app, kind, unit string
}

func (s *Store) sweepJobs(ctx context.Context, tx *sql.Tx, now, cutoff time.Time) (int, error) {
	end, at := s.retentionTime(`COALESCE("finishedAt","updatedAt")`, cutoff)
	// RETURNING ties the markers to the exact deleted rows. Do not transfer
	// normal job payloads into the service.
	rows, err := tx.QueryContext(ctx, s.rebind(`DELETE FROM "Job" WHERE id IN (
		SELECT id FROM "Job" WHERE status IN ('DONE','FAILED') AND `+end+` < ?
		ORDER BY id LIMIT 500)
		RETURNING id,type,COALESCE("applicationId",''),
		CASE WHEN (type='regenerate-unit' OR type IN `+documentJobTypes+`) AND error=? THEN input END`), at, legacyUnknownOutcome)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var count int
	var markers []expiredExecution
	for rows.Next() {
		var m expiredExecution
		var jobType string
		var raw jsonColumn
		if err := rows.Scan(&m.job, &jobType, &m.app, &raw); err != nil {
			return 0, err
		}
		count++
		if !raw.Valid || m.app == "" {
			continue
		}
		var input struct {
			ApplicationID string          `json:"applicationId"`
			MobileScope   json.RawMessage `json:"mobileScope"`
			Document      string          `json:"document"`
			UnitID        string          `json:"unitId"`
		}
		if json.Unmarshal(raw.Raw, &input) != nil {
			return 0, errors.New("unreadable legacy execution")
		}
		if input.MobileScope == nil {
			continue
		}
		if input.ApplicationID != m.app {
			return 0, errors.New("ambiguous legacy execution scope")
		}
		m.kind, m.unit = "DOCUMENT_AI", "application"
		if jobType == "regenerate-unit" {
			m.kind, m.unit = input.Document, input.UnitID
			if m.kind == "" || m.unit == "" {
				return 0, errors.New("missing legacy execution unit")
			}
		}
		markers = append(markers, m)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	stamp := now.UTC().Format("2006-01-02T15:04:05.000Z")
	for _, m := range markers {
		_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRegenerationAttempt"
			("jobId","applicationId",kind,"unitId","attemptRevision",phase,"providerStarted","createdAt","finishedAt")
			VALUES (?,?,?,?,NULL,'LEGACY_UNKNOWN',NULL,?,?) ON CONFLICT DO NOTHING`), m.job, m.app, m.kind, m.unit, stamp, stamp)
		if err != nil {
			return 0, err
		}
	}
	return count, nil
}
