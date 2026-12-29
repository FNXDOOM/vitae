package store

import (
	"context"
	"database/sql"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

func equalInterviewDate(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func (s *Store) SetInterviewDate(ctx context.Context, token, profile, app, key string, c domain.InterviewDateChange, now time.Time) (bool, error) {
	return s.applicationWrite(ctx, token, profile, app, key, "interviewDate", c, c.Revision, now, func(tx *sql.Tx, a domain.Application) error {
		if a.Status != domain.StatusInterview || !equalInterviewDate(a.NextInterviewAt, c.Previous) || equalInterviewDate(c.Previous, c.At) {
			return ErrConflict
		}
		// A pending reservation may be the only evidence of an external write.
		// Neither a confirmed link nor a partial one is safe to update locally.
		var linked bool
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT "interviewEventId" IS NOT NULL OR "interviewCalendarId" IS NOT NULL FROM "Application" WHERE id=?`), app).Scan(&linked); err != nil {
			return err
		}
		if linked {
			return ErrConflict
		}
		if err := s.setLocalRoundDate(ctx, tx, app, c, now); err != nil {
			return err
		}
		return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET "nextInterviewAt"=?,"updatedAt"=? WHERE id=? AND "profileId"=? AND "interviewEventId" IS NULL AND "interviewCalendarId" IS NULL`),
			nullTimestampArg(s.dialect, c.At), timestampArg(s.dialect, nextEntryRevision(now, a.UpdatedAt)), app, profile))
	})
}

// The application is locked. Only the last undated or upcoming round can
// move. A past round keeps its notes and timestamp when a new round starts.
func (s *Store) setLocalRoundDate(ctx context.Context, tx *sql.Tx, app string, c domain.InterviewDateChange, now time.Time) error {
	query := `SELECT id,round,"at","updatedAt" FROM "Interview" WHERE "applicationId"=? ORDER BY round DESC`
	if c.At == nil {
		query += ` LIMIT 1`
	}
	if s.dialect == DialectPostgres {
		query += ` FOR UPDATE`
	}
	var id string
	var round int
	var at nullTimestamp
	var updated timestamp
	rows, err := tx.QueryContext(ctx, s.rebind(query), app)
	if err != nil {
		return err
	}
	defer rows.Close()
	// Compare instants after decoding: SQLite dates may be either integer
	// milliseconds or ISO strings. A date already in history owns its round.
	for rows.Next() {
		var candidate string
		var number int
		var date nullTimestamp
		var revision timestamp
		if err := rows.Scan(&candidate, &number, &date, &revision); err != nil {
			return err
		}
		if number < 1 {
			return ErrConflict
		}
		if round == 0 {
			id, round, at, updated = candidate, number, date, revision
			if at.Valid && at.Time.After(now) && !equalInterviewDate(at.Pointer(), c.Previous) {
				return ErrConflict
			}
		}
		if c.At != nil && date.Valid && date.Time.Equal(*c.At) {
			if at.Valid && at.Time.After(now) && id != candidate {
				return ErrConflict
			}
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if round != 0 && (!at.Valid || at.Time.After(now)) {
		return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Interview" SET "at"=?,"updatedAt"=? WHERE id=? AND "applicationId"=?`),
			nullTimestampArg(s.dialect, c.At), timestampArg(s.dialect, nextEntryRevision(now, updated.Time)), id, app))
	}
	if c.At == nil {
		return nil
	}
	if round >= 2147483647 {
		return ErrConflict
	}
	newID, err := randomid.New("round_")
	if err != nil {
		return err
	}
	stamp := timestampArg(s.dialect, now)
	return oneRow(tx.ExecContext(ctx, s.rebind(`INSERT INTO "Interview"(id,"applicationId",round,"at","createdAt","updatedAt")
		VALUES (?,?,?,?,?,?) ON CONFLICT ("applicationId",round) DO NOTHING`), newID, app, round+1, timestampArg(s.dialect, *c.At), stamp, stamp))
}
