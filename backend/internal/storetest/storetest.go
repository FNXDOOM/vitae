//go:build integration

// Package storetest runs the repository's Prisma migrations in isolated databases.
package storetest

import (
	"crypto/rand"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

type Env struct {
	T           *testing.T
	Store       *store.Store
	DB          *sql.DB
	Now         time.Time
	databaseURL string
	postgres    bool
}

// DatabaseURL returns the isolated shared URL for a cross-process integration
// helper. It is test-only exposure; production store configuration is unchanged.
func (e *Env) DatabaseURL() string {
	return e.databaseURL
}

func isolatedPostgres(t *testing.T, raw string) string {
	return postgresCopy(t, raw, "template0")
}

// Only clone a database allocated by this fixture, never the configured admin database.
func postgresCopy(t *testing.T, raw, template string) string {
	t.Helper()
	if template != "template0" && (!strings.HasPrefix(template, "dossier_test_") ||
		strings.Trim(template, "abcdefghijklmnopqrstuvwxyz0123456789_") != "") {
		t.Fatal("invalid fixture database name")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		t.Fatal("invalid DOSSIER_TEST_POSTGRES_URL")
	}
	admin, err := sql.Open("pgx", raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close() })
	// The first migration installs citext database-wide. Parallel schemas
	// would race on extension creation and cleanup.
	if u.Host == "" || u.Query().Has("dbname") || u.Query().Has("database") {
		t.Fatal("specify a test host and database in the URL path")
	}
	name := "dossier_test_" + strings.ToLower(rand.Text())
	if _, err := admin.ExecContext(t.Context(), "CREATE DATABASE "+name+" TEMPLATE "+template); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec("DROP DATABASE " + name); err != nil {
			t.Error(err)
		}
	})
	u.Path = "/" + name
	u.RawPath = ""
	return u.String()
}

func New(t *testing.T) *Env {
	return newDatabase(t, false)
}

// NewStandalone exercises the fresh Go installer without external schema tools.
func NewStandalone(t *testing.T) *Env {
	return newDatabase(t, true)
}

func newDatabase(t *testing.T, standalone bool) *Env {
	t.Helper()
	ctx := t.Context()
	root := filepath.Join("..", "..", "..", "prisma")
	driver := "sqlite"
	databaseURL := "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "dossier.db"))
	dsn := databaseURL + "?_foreign_keys=1&_busy_timeout=5000&_journal_mode=WAL"
	if raw := os.Getenv("DOSSIER_TEST_POSTGRES_URL"); raw != "" {
		driver = "pgx"
		databaseURL = isolatedPostgres(t, raw)
		dsn = databaseURL
	} else {
		root = filepath.Join(root, "sqlite")
	}
	db, err := sql.Open(driver, dsn)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if !standalone {
		files, err := filepath.Glob(filepath.Join(root, "migrations", "*", "migration.sql"))
		if err != nil || len(files) == 0 {
			t.Fatalf("migration discovery under %s: %v", root, err)
		}
		for _, file := range files {
			script, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.ExecContext(ctx, string(script)); err != nil {
				t.Fatalf("%s: %v", file, err)
			}
		}
	}
	s, err := store.Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	e := &Env{T: t, Store: s, DB: db, Now: time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC), databaseURL: databaseURL, postgres: driver == "pgx"}
	if standalone {
		if err := s.CheckStandaloneSchema(ctx); err == nil {
			t.Fatal("blank database reported ready")
		}
		if err := s.Bootstrap(ctx, e.Now); err != nil {
			t.Fatal(err)
		}
		if err := s.CheckStandaloneSchema(ctx); err != nil {
			t.Fatal(err)
		}
		if err := s.Bootstrap(ctx, e.Now); err != store.ErrNonemptyDatabase {
			t.Fatalf("second install: %v", err)
		}
	}
	if err := s.Migrate(ctx, e.Now); err != nil {
		t.Fatal(err)
	}
	e.seed()
	return e
}

// Exec binds positional fixture values, including Prisma-formatted dates.
func (e *Env) Exec(query string, args ...any) {
	e.T.Helper()
	if e.postgres {
		for i, arg := range args {
			query = strings.Replace(query, "?", fmt.Sprintf("$%d", i+1), 1)
			if text, ok := arg.(string); ok {
				if date, err := time.Parse(time.RFC3339Nano, text); err == nil {
					args[i] = date
				}
			}
		}
	}
	if _, err := e.DB.ExecContext(e.T.Context(), query, args...); err != nil {
		e.T.Fatalf("fixture exec: %v", err)
	}
}

// JSONPlaceholder binds a JSON string to a Prisma JSON column on either dialect.
func (e *Env) JSONPlaceholder() string {
	if e.postgres {
		return "CAST(? AS JSONB)"
	}
	return "?"
}

func (e *Env) seed() {
	created := prismaTime(e.Now.Add(-7 * 24 * time.Hour))
	e.Exec(`INSERT INTO "Profile" ("id", "name", "sort", "headline", "summary", "createdAt", "updatedAt")
		VALUES ('profile-1', 'Backend', 0, 'Product designer', '', ?, ?)`, created, created)
	e.Exec(`INSERT INTO "Profile" ("id", "name", "sort", "headline", "summary", "createdAt", "updatedAt")
		VALUES ('profile-2', 'Frontend', 1, '', '', ?, ?)`, created, created)
	sentAt := prismaTime(e.Now.Add(-24 * time.Hour))
	e.Exec(`INSERT INTO "Application" (
		"id", "profileId", "title", "company", "role", "status", "furthestStage",
		"sentAt", "boardSort", "createdAt", "updatedAt"
	) VALUES (
		'app-sent', 'profile-1', 'Design Systems Lead · Forma Studio', 'Forma Studio',
		'Design Systems Lead', 'SCREENING', 'SCREENING', ?, 4, ?, ?
	)`, sentAt, sentAt, sentAt)
	e.Exec(`INSERT INTO "Application" (
		"id", "profileId", "title", "company", "role", "status", "createdAt", "updatedAt"
	) VALUES ('app-other', 'profile-2', 'Other', 'Other Co', 'Engineer', 'DRAFT', ?, ?)`, sentAt, sentAt)
}

func prismaTime(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
}
