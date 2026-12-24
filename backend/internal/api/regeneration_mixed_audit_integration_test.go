//go:build integration

package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const (
	regenerationMixedAuditTable         = "MixedJobStatusAudit"
	regenerationMixedAuditInsertTrigger = "MixedJobStatusAudit_insert"
	regenerationMixedAuditUpdateTrigger = "MixedJobStatusAudit_update"
)

// regenerationMixedStatusAudit observes real Job writes inside the disposable
// SQLite database. It is not a production migration and does not replace or
// intercept Prisma/runner persistence: each trigger writes OLD/NEW values in
// the same transaction as the real insert or status update. storetest.New is
// still the sole owner of the application schema; this fixture adds only its
// own audit table and two triggers, and removes them before the DB closes.
type regenerationMixedStatusAudit struct {
	t         *testing.T
	database  *storetest.Env
	enabled   bool
	closeOnce sync.Once
	closeErr  error
}

type regenerationMixedStatusEntry struct {
	sequence  int64
	jobID     string
	oldStatus string
	newStatus string
}

func newRegenerationMixedStatusAudit(t *testing.T, database *storetest.Env) *regenerationMixedStatusAudit {
	t.Helper()
	audit := &regenerationMixedStatusAudit{
		t:        t,
		database: database,
		enabled: !strings.HasPrefix(database.DatabaseURL(), "postgres://") &&
			!strings.HasPrefix(database.DatabaseURL(), "postgresql://"),
	}
	// Register before DDL so even a partially-created fixture is removed before
	// storetest closes the database. Later helper cleanups run first (LIFO).
	t.Cleanup(func() {
		if err := audit.close(); err != nil {
			t.Errorf("SQLite status-audit cleanup: %v", err)
		}
	})
	if !audit.enabled {
		return audit
	}
	statements := []string{
		`CREATE TABLE "MixedJobStatusAudit" (
			"sequence" INTEGER PRIMARY KEY AUTOINCREMENT,
			"jobId" TEXT NOT NULL,
			"oldStatus" TEXT,
			"newStatus" TEXT NOT NULL
		)`,
		`CREATE TRIGGER "MixedJobStatusAudit_insert"
		AFTER INSERT ON "Job" FOR EACH ROW BEGIN
			INSERT INTO "MixedJobStatusAudit" ("jobId", "oldStatus", "newStatus")
			VALUES (NEW."id", NULL, NEW."status");
		END;`,
		`CREATE TRIGGER "MixedJobStatusAudit_update"
		AFTER UPDATE OF "status" ON "Job" FOR EACH ROW
		WHEN OLD."status" <> NEW."status"
		BEGIN
			INSERT INTO "MixedJobStatusAudit" ("jobId", "oldStatus", "newStatus")
			VALUES (NEW."id", OLD."status", NEW."status");
		END;`,
	}
	for _, statement := range statements {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_, err := database.DB.ExecContext(ctx, statement)
		cancel()
		if err != nil {
			t.Fatalf("create isolated SQLite status-audit fixture: %v", err)
		}
	}
	return audit
}

func (a *regenerationMixedStatusAudit) entries(jobID string) ([]regenerationMixedStatusEntry, error) {
	if !a.enabled {
		return nil, errors.New("SQLite status audit was requested for a non-SQLite database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := a.database.DB.QueryContext(ctx, `SELECT "sequence", "jobId", "oldStatus", "newStatus"
		FROM "MixedJobStatusAudit" WHERE "jobId" = ? ORDER BY "sequence"`, jobID)
	if err != nil {
		return nil, fmt.Errorf("query status audit: %w", err)
	}
	defer rows.Close()
	var entries []regenerationMixedStatusEntry
	for rows.Next() {
		var entry regenerationMixedStatusEntry
		var oldStatus sql.NullString
		if err := rows.Scan(&entry.sequence, &entry.jobID, &oldStatus, &entry.newStatus); err != nil {
			return nil, fmt.Errorf("scan status audit: %w", err)
		}
		entry.oldStatus = oldStatus.String
		entries = append(entries, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate status audit: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close status audit: %w", err)
	}
	return entries, nil
}

// require proves the complete ordered history, not merely the current row.
// The empty old status is the AFTER INSERT record; subsequent pairs are real
// OLD->NEW values written by the runner. Exact length also detects duplicate
// claims or unexpected transitions while a provider gate is still held.
func (a *regenerationMixedStatusAudit) require(jobID string, expected [][2]string) error {
	entries, err := a.entries(jobID)
	if err != nil {
		return err
	}
	if len(entries) != len(expected) {
		return fmt.Errorf("status audit has %d entries, want %d", len(entries), len(expected))
	}
	for index, entry := range entries {
		if index > 0 && entry.sequence <= entries[index-1].sequence {
			return fmt.Errorf("status audit sequence did not increase at entry %d", index+1)
		}
		want := expected[index]
		if entry.oldStatus != want[0] || entry.newStatus != want[1] {
			return fmt.Errorf("status audit entry %d was %q->%q, want %q->%q", index+1, entry.oldStatus, entry.newStatus, want[0], want[1])
		}
	}
	return nil
}

func (a *regenerationMixedStatusAudit) requireTotal(expected int) error {
	if !a.enabled {
		return errors.New("SQLite status audit was requested for a non-SQLite database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var actual int
	if err := a.database.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM "MixedJobStatusAudit"`).Scan(&actual); err != nil {
		return fmt.Errorf("count status audit: %w", err)
	}
	if actual != expected {
		return fmt.Errorf("status audit has %d total entries, want %d", actual, expected)
	}
	return nil
}

func (a *regenerationMixedStatusAudit) close() error {
	a.closeOnce.Do(func() {
		if !a.enabled {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		var errs []error
		for _, statement := range []string{
			`DROP TRIGGER IF EXISTS "MixedJobStatusAudit_update"`,
			`DROP TRIGGER IF EXISTS "MixedJobStatusAudit_insert"`,
			`DROP TABLE IF EXISTS "MixedJobStatusAudit"`,
		} {
			if _, err := a.database.DB.ExecContext(ctx, statement); err != nil {
				errs = append(errs, err)
			}
		}
		var remaining int
		if err := a.database.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM "sqlite_master"
			WHERE "name" IN (?, ?, ?)`,
			regenerationMixedAuditTable,
			regenerationMixedAuditInsertTrigger,
			regenerationMixedAuditUpdateTrigger,
		).Scan(&remaining); err != nil {
			errs = append(errs, err)
		} else if remaining != 0 {
			errs = append(errs, fmt.Errorf("%d status-audit objects remain", remaining))
		}
		a.closeErr = errors.Join(errs...)
	})
	return a.closeErr
}
