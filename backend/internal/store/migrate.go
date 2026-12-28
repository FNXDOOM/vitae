package store

import (
	"context"
	"database/sql"
	_ "embed"
	"fmt"
	"strings"
	"time"
)

const migrationName = "001_mobile_pairing_and_idempotency"

//go:embed 002_mobile_regeneration_attempts.sql
var attemptDDL string

type migrationStatement struct {
	query string
	args  []any
}

// Migrate adds only the Go backend's additive tables. Existing Vitae tables
// and Prisma's migration history are left untouched.
func (s *Store) Migrate(ctx context.Context, now time.Time) error {
	return s.inTransaction(ctx, func(transaction *sql.Tx) error {
		return s.applyGoTables(ctx, transaction, now)
	})
}

func (s *Store) applyGoTables(ctx context.Context, transaction *sql.Tx, now time.Time) error {
	if s.dialect == DialectPostgres {
		if _, err := transaction.ExecContext(ctx, "SELECT pg_advisory_xact_lock(72131)"); err != nil {
			return fmt.Errorf("lock migration: %w", err)
		}
	}
	for _, statement := range s.migrationStatements(now) {
		if _, err := transaction.ExecContext(ctx, s.rebind(statement.query), statement.args...); err != nil {
			return fmt.Errorf("apply migration %s: %w", migrationName, err)
		}
	}
	// Plain DDL only, shared with the isolated Next database fixtures.
	for _, query := range strings.Split(attemptDDL, ";") {
		if strings.TrimSpace(query) == "" {
			continue
		}
		if _, err := transaction.ExecContext(ctx, query); err != nil {
			return fmt.Errorf("apply mobile regeneration attempts: %w", err)
		}
	}
	_, err := transaction.ExecContext(ctx, s.rebind(`INSERT INTO "DossierGoMigration" ("name", "appliedAt")
			VALUES ('002_mobile_regeneration_attempts', ?) ON CONFLICT ("name") DO NOTHING`), timestampArg(s.dialect, now))
	if err != nil {
		return fmt.Errorf("record mobile regeneration attempts: %w", err)
	}
	return nil
}

func (s *Store) migrationStatements(now time.Time) []migrationStatement {
	timestampType := "DATETIME"
	if s.dialect == DialectPostgres {
		timestampType = "TIMESTAMP(3)"
	}
	return []migrationStatement{
		{query: `CREATE TABLE IF NOT EXISTS "DossierGoMigration" (
			"name" TEXT PRIMARY KEY,
			"appliedAt" ` + timestampType + ` NOT NULL
		)`},
		{query: `CREATE TABLE IF NOT EXISTS "MobilePairing" (
			"id" TEXT PRIMARY KEY,
			"codeHash" TEXT NOT NULL,
			"secretHash" TEXT NOT NULL UNIQUE,
			"deviceName" TEXT NOT NULL DEFAULT '',
			"status" TEXT NOT NULL DEFAULT 'PENDING' CHECK ("status" IN ('PENDING', 'APPROVED', 'CONSUMED')),
			"expiresAt" ` + timestampType + ` NOT NULL,
			"createdAt" ` + timestampType + ` NOT NULL,
			"approvedAt" ` + timestampType + `,
			"consumedAt" ` + timestampType + `
		)`},
		{query: `CREATE INDEX IF NOT EXISTS "MobilePairing_status_expiresAt_idx" ON "MobilePairing"("status", "expiresAt")`},
		{query: `CREATE TABLE IF NOT EXISTS "MobileRequest" (
			"key" TEXT PRIMARY KEY,
			"tokenId" TEXT NOT NULL,
			"operation" TEXT NOT NULL,
			"resourceId" TEXT NOT NULL,
			"createdAt" ` + timestampType + ` NOT NULL
		)`},
		{query: `CREATE INDEX IF NOT EXISTS "MobileRequest_tokenId_idx" ON "MobileRequest"("tokenId")`},
		{query: `CREATE TABLE IF NOT EXISTS "GoWebSession" (
			"id" TEXT PRIMARY KEY,
			"expiresAt" ` + timestampType + ` NOT NULL
		)`},
		{query: `CREATE INDEX IF NOT EXISTS "GoWebSession_expiry" ON "GoWebSession"("expiresAt")`},
		{query: `INSERT INTO "DossierGoMigration" ("name","appliedAt")
			VALUES ('003_web_sessions',?) ON CONFLICT ("name") DO NOTHING`, args: []any{timestampArg(s.dialect, now)}},
		{query: `CREATE TABLE IF NOT EXISTS "GoJobExecution" (
			"jobId" TEXT PRIMARY KEY REFERENCES "Job"(id) ON DELETE CASCADE,
			"createdAt" ` + timestampType + ` NOT NULL
		)`},
		{query: `INSERT INTO "DossierGoMigration" ("name", "appliedAt") VALUES ('004_go_job_execution', ?) ON CONFLICT ("name") DO NOTHING`, args: []any{timestampArg(s.dialect, now)}},
		{query: `CREATE TABLE IF NOT EXISTS "GoProfileTranslation" (
			id TEXT PRIMARY KEY,
			"sourceId" TEXT NOT NULL,
			"copyId" TEXT NOT NULL UNIQUE REFERENCES "Profile"(id) ON DELETE CASCADE,
			"tokenId" TEXT NOT NULL,
			"requestKey" TEXT NOT NULL,
			operation TEXT NOT NULL,
			language TEXT NOT NULL,
			"sourceRevision" TEXT NOT NULL,
			"copyRevision" TEXT NOT NULL,
			source TEXT NOT NULL,
			phase TEXT NOT NULL CHECK (phase IN ('QUEUED','PREPARING','PROVIDER_STARTED','COMMITTED','SUCCEEDED','FAILED_PRE_PROVIDER','UNKNOWN')),
			"providerStarted" BOOLEAN NOT NULL DEFAULT FALSE,
			"createdAt" ` + timestampType + ` NOT NULL,
			"updatedAt" ` + timestampType + ` NOT NULL,
			"finishedAt" ` + timestampType + `
		)`},
		{query: `CREATE UNIQUE INDEX IF NOT EXISTS "GoProfileTranslation_request" ON "GoProfileTranslation"("tokenId","requestKey")`},
		{query: `INSERT INTO "DossierGoMigration" ("name","appliedAt") VALUES ('005_profile_translation',?) ON CONFLICT ("name") DO NOTHING`, args: []any{timestampArg(s.dialect, now)}},
		{query: `CREATE TABLE IF NOT EXISTS "GoPortalScope" (
			"jobId" TEXT PRIMARY KEY REFERENCES "GoJobExecution"("jobId") ON DELETE CASCADE,
			"searchId" TEXT NOT NULL,
			"profileId" TEXT NOT NULL,
			"tokenId" TEXT NOT NULL,
			"receiptKey" TEXT NOT NULL UNIQUE,
			operation TEXT NOT NULL
		)`},
		{query: `INSERT INTO "DossierGoMigration" ("name","appliedAt") VALUES ('006_portal_scope',?) ON CONFLICT ("name") DO NOTHING`, args: []any{timestampArg(s.dialect, now)}},
		{query: `CREATE TABLE IF NOT EXISTS "GoWorkerLease" (
			queue TEXT PRIMARY KEY, owner TEXT NOT NULL, expires BIGINT NOT NULL
		)`},
		{query: `INSERT INTO "DossierGoMigration" ("name","appliedAt") VALUES ('007_worker_leases',?) ON CONFLICT ("name") DO NOTHING`, args: []any{timestampArg(s.dialect, now)}},
		{
			query: `INSERT INTO "DossierGoMigration" ("name", "appliedAt") VALUES ('` + migrationName + `', ?) ON CONFLICT ("name") DO NOTHING`,
			args:  []any{timestampArg(s.dialect, now)},
		},
	}
}
