//go:build integration

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Exercise the supported boundary in a disposable database. Timings are
// diagnostics, never thresholds for shared build machines.
func TestWorkspaceLibraryLoad(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_WORKSPACE_LOAD") != "1" {
		t.Skip("opt-in 5000-posting concurrency fixture")
	}
	e := newTestAPI(t)
	e.server.config.WorkspacePostings = true
	const path = workspaceEndpoint + "postings"
	const size = 5000
	e.database.Exec(`WITH RECURSIVE series(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM series WHERE n<5000)
		INSERT INTO "Posting" (id,source,"externalId",title,company,place,url,"updatedAt")
		SELECT 'load-' || n,'local','ext-' || n,'Software engineer','Company ' || n,'Berlin','https://example.test/' || n,? FROM series`, e.database.Now)
	writer := bearer(e.issueToken(t, false))
	reader := bearer(e.issueToken(t, true))
	type page struct {
		Revision string
		Items    []struct {
			ID   string
			Seen bool
		}
	}
	load := func() page {
		r := e.request(t, "GET", path, nil, reader)
		if r.Code != 200 {
			t.Fatalf("read: %d", r.Code)
		}
		result := decodeBody[page](t, r)
		if len(result.Items) != size {
			t.Fatalf("unexpected size %d", len(result.Items))
		}
		return result
	}
	initial := load()
	ids := make([]string, 500)
	for i, row := range initial.Items[size-len(ids):] {
		ids[i] = row.ID
	}
	body := map[string]any{"action": "SEEN", "ids": ids, "revision": initial.Revision}
	const key = "workspace-load-shared-key"
	writer["Idempotency-Key"] = key
	type sample struct {
		code     int
		elapsed  time.Duration
		replay   bool
		read     bool
		complete bool
	}
	const workers = 4
	const rounds = 5
	deadline := time.Now().Add(60 * time.Second)
	var reads, writes []time.Duration
	conflicts, applied, replayed := 0, 0, 0
	start := time.Now()
	for round := 0; round < rounds; round++ {
		if time.Now().After(deadline) {
			t.Fatal("load budget exceeded")
		}
		barrier := make(chan struct{})
		results := make(chan sample, workers)
		for worker := 0; worker < workers; worker++ {
			go func() {
				<-barrier
				begin := time.Now()
				if worker < 2 {
					r := e.request(t, "POST", path, body, writer)
					results <- sample{code: r.Code, elapsed: time.Since(begin), replay: r.Header().Get("Idempotency-Replayed") == "true"}
					return
				}
				r := e.request(t, "GET", path, nil, reader)
				duration := time.Since(begin)
				var got page
				valid := json.Unmarshal(r.Body.Bytes(), &got) == nil && len(got.Items) == size
				if valid {
					committed := got.Items[size-1].Seen
					for i, row := range got.Items {
						if row.ID != initial.Items[i].ID || row.Seen != (committed && i >= size-len(ids)) {
							valid = false
							break
						}
					}
				}
				results <- sample{code: r.Code, elapsed: duration, read: true, complete: valid}
			}()
		}
		close(barrier)
		for range workers {
			r := <-results
			switch {
			case r.read && (r.code != 200 || !r.complete):
				t.Errorf("inconsistent read or status %d", r.code)
			case r.code == 409:
				conflicts++
			case r.code != 200:
				t.Errorf("load returned %d", r.code)
			case r.read:
				reads = append(reads, r.elapsed)
			default:
				writes = append(writes, r.elapsed)
				if r.replay {
					replayed++
				} else {
					applied++
				}
			}
		}
		if t.Failed() {
			return
		}
	}
	elapsed := time.Since(start)
	if applied != 1 || replayed == 0 || len(reads) != 2*rounds || len(writes)+conflicts != 2*rounds {
		t.Fatalf("commits=%d replays=%d complete reads=%d conflicts=%d", applied, replayed, len(reads), conflicts)
	}
	final := load()
	workspacePost(t, e, path, writer, "workspace-load-stale-key", body, 409, false)
	for i, row := range final.Items {
		if row.ID != initial.Items[i].ID || row.Seen != (i >= size-len(ids)) {
			t.Fatal("wrong batch or partial commit")
		}
	}
	var receipts int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "MobileRequest"`).Scan(&receipts); err != nil || receipts != 1 {
		t.Fatalf("receipts=%d: %v", receipts, err)
	}
	stats := func(samples []time.Duration) string {
		slices.Sort(samples)
		return fmt.Sprintf("n=%d p50=%s p95=%s", len(samples), samples[(len(samples)-1)/2], samples[(95*len(samples)-1)/100])
	}
	t.Logf("library=%d selected=%d reads[%s] writes including replay[%s] conflicts=%d receipts=%d %.1f req/s", size, len(ids), stats(reads), stats(writes), conflicts, receipts, float64(workers*rounds)/elapsed.Seconds())
	e.database.Exec(`INSERT INTO "Posting" (id,source,"externalId","updatedAt") VALUES ('overflow','local','overflow',?)`, e.database.Now)
	if r := e.request(t, "GET", path, nil, reader); r.Code != 409 {
		t.Fatalf("oversized read: %d", r.Code)
	}
	workspacePost(t, e, path, writer, key, body, 200, true)
}

func TestWorkspaceReceiptSweep(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_WORKSPACE_LOAD") != "1" {
		t.Skip("opt-in synthetic receipt retention fixture")
	}
	e := newTestAPI(t)
	// Exercise the real workspace receipt format with its issuing token removed.
	e.server.config.WorkspaceFacts = true
	writer := bearer(e.issueToken(t, false))
	const path = workspaceEndpoint + "facts"
	workspacePost(t, e, path, writer, "workspace-sweep-control", map[string]any{
		"revision": workspaceFacts(t, e, path, writer).Revision,
		"action":   "ADD", "text": "Retention control", "confirmShared": true,
	}, 200, false)
	if r := e.request(t, "DELETE", "/api/mobile/v1/session", nil, writer); r.Code != 204 {
		t.Fatalf("revoke workspace token: %d", r.Code)
	}
	e.issueToken(t, false)
	e.database.Exec(`INSERT INTO "GoWebSession" (id,"expiresAt") VALUES ('web_active',?)`, e.database.Now.Add(time.Hour))
	e.database.Exec(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt")
		VALUES ('browser-retry','web_active','document-change:fixture','doc',?)`, e.database.Now)
	e.database.Exec(`WITH RECURSIVE series(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM series WHERE n<3001)
		INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt")
		SELECT 'sweep-' || n, CASE WHEN n<=1000 THEN (SELECT id FROM "PersonalToken" LIMIT 1) ELSE 'revoked' END,
		CASE WHEN n<=2001 THEN 'position-score:completed' ELSE 'score:started' END,'absent',? FROM series`, e.database.Now)
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	web := exec.CommandContext(ctx, "node", "node_modules/vitest/vitest.mjs", "run", "--project", "node", "src/test/receipt-sweep-helper.test.ts")
	web.Dir = filepath.Join("..", "..", "..")
	dataDir := t.TempDir()
	web.Env = regenerationMixedEnvironment(map[string]string{
		"CI": "1", "VITAE_RECEIPT_TEST_DB": e.database.DatabaseURL(), "DOSSIER_DATA_DIR": dataDir,
	}, "DOSSIER_TEST_POSTGRES_URL", "DATABASE_URL", "TEST_DATABASE_URL")
	web.WaitDelay = 5 * time.Second
	report, err := web.CombinedOutput()
	if err != nil {
		t.Fatalf("receipt sweep: %v: %s", err, strings.ReplaceAll(string(report), e.database.DatabaseURL(), "[fixture]"))
	}
	timings, err := os.ReadFile(filepath.Join(dataDir, "receipt-sweep.json"))
	var ms []float64
	if err != nil || json.Unmarshal(timings, &ms) != nil || len(ms) != 4 {
		t.Fatalf("missing or invalid sweep measurements: %v", err)
	}
	t.Logf("receipt sweep ms: %.2f", ms)
}
