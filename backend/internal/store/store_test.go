package store

import (
	"net/url"
	"strings"
	"testing"
)

func TestRebindPostgres(t *testing.T) {
	t.Parallel()
	store := &Store{dialect: DialectPostgres}
	query := `SELECT * FROM "Application" WHERE "id" = ? AND "status" = ?`
	want := `SELECT * FROM "Application" WHERE "id" = $1 AND "status" = $2`
	if got := store.rebind(query); got != want {
		t.Errorf("rebind() = %s, want %s", got, want)
	}
}

func TestSQLiteDataSource(t *testing.T) {
	t.Parallel()
	dsn, err := sqliteDataSource("file:/tmp/dossier.db")
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	if query.Get("_foreign_keys") != "1" || query.Get("_txlock") != "immediate" || query.Get("_timezone") != "UTC" {
		t.Errorf("SQLite DSN = %s", dsn)
	}
	if _, err := sqliteDataSource("file:/tmp/dossier.db?_pragma=foreign_keys(1)"); err == nil || !strings.Contains(err.Error(), "_pragma") {
		t.Errorf("unsafe pragma error = %v", err)
	}
}
