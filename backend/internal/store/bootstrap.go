package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/FNXDOOM/vitae/schema"
)

var ErrNonemptyDatabase = errors.New("init-db requires a new empty database; existing installations must use normal startup")

// Bootstrap is an explicit fresh install. Never infer the migration version of
// an existing installation or mark SQL as applied in its Prisma history.
func (s *Store) Bootstrap(ctx context.Context, now time.Time) error {
	pattern := "sqlite/migrations/*/migration.sql"
	occupied := `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name NOT GLOB 'sqlite_*')`
	if s.dialect == DialectPostgres {
		pattern = "migrations/*/migration.sql"
		occupied = `SELECT current_schema() IS DISTINCT FROM 'public' OR EXISTS (
			SELECT 1 FROM pg_class c JOIN pg_namespace n ON c.relnamespace=n.oid
			WHERE n.nspname <> 'information_schema' AND left(n.nspname,3) <> 'pg_')`
	}
	files, err := fs.Glob(schema.Files, pattern)
	if err != nil || len(files) == 0 {
		return errors.New("no embedded migration history")
	}
	return s.inTransaction(ctx, func(tx *sql.Tx) error {
		if s.dialect == DialectPostgres {
			if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(72131)"); err != nil {
				return err
			}
		}
		var used bool
		if err := tx.QueryRowContext(ctx, occupied).Scan(&used); err != nil {
			return err
		}
		if used {
			return ErrNonemptyDatabase
		}
		for _, file := range files {
			script, err := schema.Files.ReadFile(file)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, string(script)); err != nil {
				return fmt.Errorf("bootstrap %s: %w", file, err)
			}
		}
		if s.dialect == DialectSQLite {
			var violations int
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM pragma_foreign_key_check").Scan(&violations); err != nil {
				return err
			}
			if violations != 0 {
				return errors.New("foreign key check failed during initialization")
			}
		}
		if err := s.seedThemes(ctx, tx, now); err != nil {
			return err
		}
		return s.applyGoTables(ctx, tx, now)
	})
}

// CheckStandaloneSchema prevents an accidental start against a blank file
// from leaving a partial installation that init-db would then refuse.
func (s *Store) CheckStandaloneSchema(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `SELECT p."settings",a."profileId",t."passwordFingerprint",l."blockedUntil"
		FROM "Profile" p, "Application" a, "PersonalToken" t, "LoginThrottle" l WHERE 1=0`)
	if err != nil {
		return fmt.Errorf("expected an initialized Vitae database (use init-db only for a fresh installation): %w", err)
	}
	return nil
}
