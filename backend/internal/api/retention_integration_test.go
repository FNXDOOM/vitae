//go:build integration

package api

import (
	"testing"
	"time"
)

func TestStandaloneRetention(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	now := db.Now
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339Nano) }
	old, edge, recent := at(-25*time.Hour), at(-24*time.Hour), at(-2*time.Hour)
	const unknown = "Vitae restarted while this mobile rewrite was running, so its outcome is unknown. Check the document before making another change."
	db.Exec(`INSERT INTO "Job" (id,type,status,input,"updatedAt","finishedAt","applicationId",error) VALUES
		('unit','regenerate-unit','FAILED',`+db.JSONPlaceholder()+`,?,?,'app-sent',?),
		('whole','refine','FAILED',`+db.JSONPlaceholder()+`,?,?,'app-sent',?),
		('missing-end','read-posting','DONE','{}',?,NULL,NULL,NULL),
		('edge','read-posting','DONE','{}',?,?,NULL,NULL),
		('recent','read-posting','FAILED','{}',?,?,NULL,NULL),
		('queued','read-posting','QUEUED','{}',?,NULL,NULL,NULL),
		('running','read-posting','RUNNING','{}',?,NULL,NULL,NULL)`,
		`{"applicationId":"app-sent","mobileScope":{},"document":"RESUME","unitId":"summary"}`, recent, old, unknown,
		`{"applicationId":"app-sent","mobileScope":{}}`, recent, old, unknown, old, old, edge, old, recent, old, old)
	db.Exec(`INSERT INTO "ClaudePaste" (id,text,"expiresAt") VALUES ('past','private',?),('future','future',?)`, at(0), at(time.Millisecond))
	db.Exec(`INSERT INTO "GoWebSession" (id,"expiresAt") VALUES ('web_live',?),('web_old',?)`, at(time.Hour), at(0))
	e.issueToken(t, false)
	db.Exec(`UPDATE "PersonalToken" SET "expiresAt"=?`, old)
	db.Exec(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt") VALUES
		('active','web_live','document-change:hash','doc',?),
		('expired','web_old','document-change:hash','doc',?),
		('orphan','deleted','regenerate-unit:hash','unit',?),
		('pending','deleted','position-score:hash','running',?),
		('uncertain','deleted','score:started','absent',?),
		('renewable',(SELECT id FROM "PersonalToken" LIMIT 1),'document-change:hash','doc',?)`, old, old, old, old, old, old)
	check := func(query string, want int) {
		t.Helper()
		var n int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM ` + query).Scan(&n); err != nil || n != want {
			t.Fatalf("%s: got %d want %d: %v", query, n, want, err)
		}
	}
	sweep := func(want int) {
		t.Helper()
		result, err := db.Store.SweepRetention(t.Context(), now)
		if err != nil || result.Jobs != want {
			t.Fatalf("sweep: %+v, want %d jobs: %v", result, want, err)
		}
	}
	// A failure after removing job payloads must roll back the entire sweep.
	db.Exec(`ALTER TABLE "MobileRequest" RENAME TO "HiddenRequests"`)
	if _, err := db.Store.SweepRetention(t.Context(), now); err == nil {
		t.Fatal("missing receipt table ignored")
	}
	check(`"Job"`, 7)
	check(`"MobileRegenerationAttempt"`, 0)
	db.Exec(`ALTER TABLE "HiddenRequests" RENAME TO "MobileRequest"`)
	sweep(3)
	sweep(0)
	check(`"Job" WHERE id IN ('running','queued','edge','recent')`, 4)
	check(`"MobileRegenerationAttempt" WHERE phase='LEGACY_UNKNOWN' AND "attemptRevision" IS NULL AND "providerStarted" IS NULL
		AND ((kind='RESUME' AND "unitId"='summary') OR (kind='DOCUMENT_AI' AND "unitId"='application'))`, 2)
	check(`"ClaudePaste"`, 1)
	check(`"ClaudePaste" WHERE id='future'`, 1)
	check(`"MobileRequest"`, 4)
	check(`"MobileRequest" WHERE "key" IN ('pending','uncertain','renewable','active')`, 4)
	check(`"GoWebSession" WHERE id='web_old'`, 0)
	db.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('jobRetentionHours','168',?)`, old)
	sweep(0)
	db.Exec(`UPDATE "Setting" SET value='1' WHERE "key"='jobRetentionHours'`)
	sweep(2)
	check(`"Job"`, 2)
	db.Exec(`WITH RECURSIVE series(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM series WHERE n<501)
		INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt")
		SELECT 'gone-' || n,'deleted','document-change:hash','doc',? FROM series`, old)
	sweep(0)
	check(`"MobileRequest"`, 5)
	sweep(0)
	check(`"MobileRequest"`, 4)
}
