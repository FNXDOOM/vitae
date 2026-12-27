package store

import (
	"context"
	"database/sql"
	"time"
)

// Web session IDs are public request scopes, never credentials. Only the
// authenticated, encrypted cookie can prove possession of a session.
func (s *Store) StartWebSession(ctx context.Context, id string, now, expiry time.Time) error {
	return s.inTransaction(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.rebind(`DELETE FROM "GoWebSession" WHERE "expiresAt" <= ?`), timestampArg(s.dialect, now)); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "GoWebSession" (id,"expiresAt") VALUES (?,?)`), id, timestampArg(s.dialect, expiry))
		return err
	})
}

func (s *Store) WebSessionActive(ctx context.Context, id string, now time.Time) (bool, error) {
	var active bool
	err := s.db.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "GoWebSession" WHERE id=? AND "expiresAt">?)`), id, timestampArg(s.dialect, now)).Scan(&active)
	return active, err
}

func (s *Store) EndWebSession(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, s.rebind(`DELETE FROM "GoWebSession" WHERE id=?`), id)
	return err
}

// Keep these rows and their lock order compatible with login-throttle.ts.
type loginCounter struct {
	failures     int
	start, until time.Time
}

func (c loginCounter) next(now time.Time, global bool) loginCounter {
	limit, window := 5, time.Minute
	if global {
		limit, window = 30, 10*time.Minute
	}
	const maxBlock = 15 * time.Minute
	if c.failures == 0 || (c.until.IsZero() && now.Sub(c.start) > window) ||
		(!c.until.IsZero() && now.Sub(c.until) > maxBlock) {
		c = loginCounter{start: now}
	}
	c.failures++
	if c.failures >= limit {
		block := 30 * time.Second << min(c.failures-limit, 5)
		c.until = now.Add(min(block, maxBlock))
	}
	return c
}

func (s *Store) lockLogin(ctx context.Context, tx *sql.Tx, key string, now time.Time) (loginCounter, error) {
	var c loginCounter
	var start timestamp
	var until nullTimestamp
	at := timestampArg(s.dialect, now)
	err := tx.QueryRowContext(ctx, s.rebind(`INSERT INTO "LoginThrottle" (key,"windowStart","updatedAt")
		VALUES (?,?,?) ON CONFLICT (key) DO UPDATE SET key=excluded.key
		RETURNING failures,"windowStart","blockedUntil"`), key, at, at).Scan(&c.failures, &start, &until)
	c.start, c.until = start.Time, until.Time
	return c, err
}

func (s *Store) saveLogin(ctx context.Context, tx *sql.Tx, key string, c loginCounter, now time.Time) error {
	var until any
	if !c.until.IsZero() {
		until = timestampArg(s.dialect, c.until)
	}
	_, err := tx.ExecContext(ctx, s.rebind(`UPDATE "LoginThrottle" SET failures=?,"windowStart"=?,
		"blockedUntil"=?,"updatedAt"=? WHERE key=?`), c.failures, timestampArg(s.dialect, c.start), until, timestampArg(s.dialect, now), key)
	return err
}

// BeginLogin charges both limits before hashing. The caller runs the returned
// completion function only on success; no database lock spans password work.
func (s *Store) BeginLogin(ctx context.Context, ip, browser string, now time.Time) (time.Duration, func() error, error) {
	now = now.UTC().Truncate(time.Millisecond)
	client, other := "ip:"+ip, "*"
	if browser != "" {
		other = "browser:" + browser
	}
	var before, after loginCounter
	var wait time.Duration
	err := s.inTransaction(ctx, func(tx *sql.Tx) error {
		local, err := s.lockLogin(ctx, tx, client, now)
		if err != nil {
			return err
		}
		before, err = s.lockLogin(ctx, tx, other, now)
		if err != nil {
			return err
		}
		wait = max(0, local.until.Sub(now), before.until.Sub(now))
		if wait > 0 {
			return nil
		}
		if err := s.saveLogin(ctx, tx, client, local.next(now, false), now); err != nil {
			return err
		}
		after = before.next(now, other == "*")
		if err := s.saveLogin(ctx, tx, other, after, now); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM "LoginThrottle" WHERE "updatedAt" < ?`), timestampArg(s.dialect, now.Add(-24*time.Hour)))
		return err
	})
	if err != nil || wait > 0 {
		return wait, nil, err
	}
	return 0, func() error {
		return s.inTransaction(ctx, func(tx *sql.Tx) error {
			remove := s.rebind(`DELETE FROM "LoginThrottle" WHERE key=?`)
			if _, err := tx.ExecContext(ctx, remove, client); err != nil {
				return err
			}
			if other != "*" {
				_, err := tx.ExecContext(ctx, remove, other)
				return err
			}
			current, err := s.lockLogin(ctx, tx, other, now)
			if err != nil || current.failures == 0 {
				return err
			}
			if current.failures == after.failures && current.start.Equal(after.start) && current.until.Equal(after.until) {
				current = before
			} else if current.start.Equal(after.start) {
				// Other clients may have started a block since we reserved.
				current.failures--
			}
			return s.saveLogin(ctx, tx, other, current, now)
		})
	}, nil
}
