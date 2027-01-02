package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

type workerLeaseKey struct{}
type workerLease struct{ queue, owner string }

func (s *Store) leaseClock() string {
	if s.dialect == DialectPostgres {
		return `floor(extract(epoch from clock_timestamp()))::bigint`
	}
	return `unixepoch()`
}

// AcquireWorkerLease must precede recovery. Use database time so process clock
// skew cannot fence a healthy owner. The returned release runs after draining.
func (s *Store) AcquireWorkerLease(parent context.Context, queue string) (context.Context, func(), error) {
	if queue != "ai" && queue != "portal" && queue != "notification" {
		return nil, nil, ErrValidation
	}
	owner, err := randomid.New("worker_")
	if err != nil {
		return nil, nil, err
	}
	clock := s.leaseClock()
	stmt := `INSERT INTO "GoWorkerLease" (queue,owner,expires) VALUES (?,?,` + clock + `+60)
		ON CONFLICT(queue) DO UPDATE SET owner=excluded.owner,expires=excluded.expires
		WHERE "GoWorkerLease".expires<=` + clock
	acquire, end := context.WithTimeout(parent, 10*time.Second)
	defer end()
	if err := oneRow(s.db.ExecContext(acquire, s.rebind(stmt), queue, owner)); err != nil {
		return nil, nil, fmt.Errorf("acquire %s worker lease: %w", queue, err)
	}

	ctx, cancel := context.WithCancel(context.WithValue(parent, workerLeaseKey{}, workerLease{queue, owner}))
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				renew, stop := context.WithTimeout(ctx, 10*time.Second)
				err := oneRow(s.db.ExecContext(renew, s.rebind(`UPDATE "GoWorkerLease" SET expires=`+clock+`+60 WHERE queue=? AND owner=? AND expires>`+clock), queue, owner))
				stop()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()
	release := func() {
		cancel()
		<-done
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		// If cleanup fails, expiration still allows takeover after one minute.
		_, _ = s.db.ExecContext(cleanup, s.rebind(`DELETE FROM "GoWorkerLease" WHERE queue=? AND owner=?`), queue, owner)
	}
	return ctx, release, nil
}

// Hold the lease through commit. No lock is held during external I/O. A
// suspended worker that resumes after takeover cannot reserve or persist.
func (s *Store) checkWorkerLease(ctx context.Context, tx *sql.Tx, lease workerLease) error {
	stmt := `SELECT 1 FROM "GoWorkerLease" WHERE queue=? AND owner=? AND expires>` + s.leaseClock()
	if s.dialect == DialectPostgres {
		stmt += ` FOR SHARE`
	}
	var n int
	err := tx.QueryRowContext(ctx, s.rebind(stmt), lease.queue, lease.owner).Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	return err
}
