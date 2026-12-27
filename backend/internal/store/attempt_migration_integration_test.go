//go:build integration

package store_test

import (
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestAttemptMigrationPreservesLegacyBindings(t *testing.T) {
	e := storetest.New(t)
	// Recreate a populated installation at migration 001 in the test database.
	e.Exec(`DROP TABLE "MobileRegenerationAttempt"`)
	e.Exec(`DROP TABLE "GoWebSession"`)
	e.Exec(`DELETE FROM "DossierGoMigration" WHERE "name"='003_web_sessions'`)
	e.Exec(`DELETE FROM "DossierGoMigration" WHERE "name"='002_mobile_regeneration_attempts'`)
	e.Exec(`INSERT INTO "MobileRequest" ("key","tokenId","operation","resourceId","createdAt")
		VALUES ('legacy','device','regenerate-unit:old','old-job',?)`, e.Now)
	for range 2 {
		if err := e.Store.Migrate(t.Context(), e.Now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	var migrations, bindings, attempts int
	if err := e.DB.QueryRowContext(t.Context(), `SELECT
		(SELECT COUNT(*) FROM "DossierGoMigration"),
		(SELECT COUNT(*) FROM "MobileRequest" WHERE "key"='legacy' AND "resourceId"='old-job'),
		(SELECT COUNT(*) FROM "MobileRegenerationAttempt")`).Scan(&migrations, &bindings, &attempts); err != nil {
		t.Fatal(err)
	}
	if migrations != 3 || bindings != 1 || attempts != 0 {
		t.Fatalf("migration records=%d, legacy bindings=%d, fabricated attempts=%d", migrations, bindings, attempts)
	}
}
