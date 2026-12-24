//go:build integration

package storetest

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

// Reopen an independent snapshot with the migrated application. PostgreSQL
// uses a quiescent same-cluster copy; off-host backup tooling is a separate gate.
func TestRestoreMobileState(t *testing.T) {
	ctx := t.Context()
	e := New(t)
	e.SeedDocuments()
	_, err := e.Store.ChangeApplicationStatus(ctx, domain.StatusChangeInput{
		ApplicationID: "app-other", ProfileID: "profile-2", To: domain.StatusSent,
		ExpectedUpdatedAt: e.Now.Add(-24 * time.Hour), Now: e.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	e.Exec(`INSERT INTO "PersonalToken" (id,name,hash,"passwordFingerprint","readOnly","createdAt")
		VALUES ('phone','Fixture','test-hash','test-fingerprint',true,?)`, prismaTime(e.Now))
	e.SeedJob(JobFixture{ID: "attempt", Type: "regenerate-unit", Key: "fixture", ApplicationID: "app-sent", Status: "RUNNING", Input: `{}`})
	e.SeedMobileRequest(MobileRequestFixture{Key: "binding", TokenID: "phone", Operation: "regenerate-unit:fixture", ResourceID: "attempt"})
	e.Exec(`INSERT INTO "MobileRegenerationAttempt" ("jobId","applicationId",kind,"unitId","attemptRevision",phase,"providerStarted","createdAt","providerStartedAt")
		VALUES ('attempt','app-sent','RESUME','summary',1,'QUARANTINED',true,'2026-12-19T12:00:00Z','2026-12-19T12:00:01Z')`)
	e.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash","mobileReceipt") VALUES ('incoming','body','receipt')`)
	e.Exec(`UPDATE "Application" SET "interviewEventId"='pending:0123456789abcdef0123456789abcdef' WHERE id='app-sent'`)
	var frozen, version, event string
	if err := e.DB.QueryRow(`SELECT CAST(a.frozen AS TEXT), CAST(v.units AS TEXT), h.id
		FROM "Application" a JOIN "StatusEvent" h ON h."applicationId"=a.id
		CROSS JOIN "DocumentVersion" v WHERE a.id='app-other' AND v.id='ver-old'`).Scan(&frozen, &version, &event); err != nil {
		t.Fatal(err)
	}
	if frozen == "" || frozen == "null" || !strings.HasPrefix(event, "ev2_") {
		t.Fatal("incomplete source snapshot")
	}
	if err := e.Store.Close(); err != nil {
		t.Fatal(err)
	}
	driver := "sqlite"
	destination := "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "restored.db"))
	if e.postgres {
		driver = "pgx"
		if err := e.DB.Close(); err != nil {
			t.Fatal(err)
		}
		source, err := url.Parse(e.DatabaseURL())
		if err != nil {
			t.Fatal("invalid test URL")
		}
		destination = postgresCopy(t, os.Getenv("DOSSIER_TEST_POSTGRES_URL"), strings.TrimPrefix(source.Path, "/"))
	} else {
		e.Exec(`VACUUM INTO ?`, strings.TrimPrefix(destination, "file:"))
		if err := e.DB.Close(); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open(driver, destination)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	restored, err := store.Open(ctx, destination)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	for range 2 {
		if err := restored.Migrate(ctx, e.Now); err != nil {
			t.Fatal(err)
		}
	}
	identity, err := restored.VerifyPersonalToken(ctx, "test-hash", "test-fingerprint", e.Now)
	if err != nil || identity.ID != "phone" || !identity.ReadOnly {
		t.Fatalf("token permissions changed: %v", err)
	}
	if _, err := restored.VerifyPersonalToken(ctx, "test-hash", "changed", e.Now); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatalf("wrong fingerprint: %v", err)
	}
	for _, tc := range []struct {
		app, profile string
		visible      bool
	}{
		{"app-other", "profile-2", true}, {"app-other", "profile-1", false},
		{"app-empty", "profile-1", true}, {"app-review", "profile-1", false},
	} {
		_, err := restored.GetApplication(ctx, tc.app, tc.profile)
		if (tc.visible && err != nil) || (!tc.visible && !errors.Is(err, store.ErrNotFound)) {
			t.Fatalf("visibility %s/%s: %v", tc.app, tc.profile, err)
		}
	}
	var gotFrozen, gotVersion, gotEvent string
	if err := db.QueryRow(`SELECT CAST(a.frozen AS TEXT), CAST(v.units AS TEXT), h.id
		FROM "Application" a JOIN "StatusEvent" h ON h."applicationId"=a.id
		CROSS JOIN "DocumentVersion" v WHERE a.id='app-other' AND a.status='SENT' AND v.id='ver-old'`).Scan(&gotFrozen, &gotVersion, &gotEvent); err != nil {
		t.Fatal(err)
	}
	if gotFrozen != frozen || gotVersion != version || gotEvent != event {
		t.Fatal("snapshot, document version or status history changed")
	}
	for label, query := range map[string]string{
		"attempt": `SELECT COUNT(*) FROM "MobileRegenerationAttempt" a JOIN "Job" j ON j.id=a."jobId"
			JOIN "MobileRequest" r ON r."resourceId"=j.id WHERE a.phase='QUARANTINED' AND a."providerStarted" AND r."tokenId"='phone' AND r."key"='binding'`,
		"delivery": `SELECT COUNT(*) FROM "GmailReplyDelivery" WHERE "mobileReceipt"='receipt' AND "sentId" IS NULL`,
		"calendar": `SELECT COUNT(*) FROM "Application" WHERE id='app-sent' AND "interviewEventId"='pending:0123456789abcdef0123456789abcdef'`,
	} {
		var n int
		if err := db.QueryRowContext(ctx, query).Scan(&n); err != nil || n != 1 {
			t.Errorf("%s: expected one surviving reservation, got %d: %v", label, n, err)
		}
	}
}
