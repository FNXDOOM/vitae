//go:build integration

package jobs_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func realPortalWorkerFixture(t *testing.T, fail bool) (*storetest.Env, storetest.PortalFixture, *jobs.PortalWorker, *atomic.Int32) {
	e, f := storetest.SeedPortal(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agent/jobs/search" {
			http.NotFound(w, r)
			return
		}
		calls.Add(1)
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected credential")
		}
		if fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.URL.Query().Get("q") != f.Query.Keywords+" in "+f.Query.Place || r.URL.Query().Get("limit") != "20" {
			t.Errorf("incorrect portal request: %s", r.URL.String())
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"public_slug": "one-complete", "title": "Backend engineer", "company": "Northwind", "location": "Berlin", "description": "Full result", "complete": true}, map[string]any{"public_slug": "excluded", "title": "Go engineer", "company": "Banned Consulting", "description": "Do not add"}}, "meta": map[string]any{"total": 0}})
	}))
	t.Cleanup(server.Close)
	adapter, err := jobsearch.NewFreehire(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := jobs.NewPortalWorker(e.Store, adapter)
	if err != nil {
		t.Fatal(err)
	}
	if !worker.SupportsPortalSearch() {
		t.Fatal("real worker absent")
	}
	return e, f, worker, &calls
}

func requirePortalState(t *testing.T, e *storetest.Env, want string) {
	t.Helper()
	var raw string
	if err := e.DB.QueryRow(`SELECT portals FROM "PostingSearch"`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var states []jobsearch.PortalState
	if err := json.Unmarshal([]byte(raw), &states); err != nil || len(states) != 1 || states[0].ID != jobsearch.Freehire || states[0].Status != want {
		t.Fatalf("portal states=%s err=%v", raw, err)
	}
}

func TestRealPortalWorkerCompletesOnce(t *testing.T) {
	e, f, worker, calls := realPortalWorkerFixture(t, false)
	result, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now)
	if err != nil || result.Status != "QUEUED" {
		t.Fatalf("start=%+v %v", result, err)
	}
	ids, err := e.Store.QueuedPortalJobIDs(t.Context(), 1)
	if err != nil || len(ids) != 1 {
		t.Fatalf("ids=%v %v", ids, err)
	}
	if err := worker.Process(t.Context(), ids[0]); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("provider completions=%d", calls.Load())
	}
	status, err := e.Store.PortalSearchStatus(t.Context(), f.Command.TokenID, f.Command.ProfileID, f.Command.RequestKey, e.Now)
	if err != nil || status.Status != "DONE" || status.Found != 1 {
		t.Fatalf("status=%+v %v", status, err)
	}
	if err := worker.Process(t.Context(), ids[0]); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("processing one job twice reached the provider")
	}
	var count int
	if err := e.DB.QueryRow(scoreSQLBinder(`SELECT count(*) FROM "Posting" WHERE source='FREEHIRE'`)).Scan(&count); err != nil || count != 1 {
		t.Fatalf("provider posting rows=%d %v", count, err)
	}
	requirePortalState(t, e, "done")
}

func TestRealPortalWorkerFailureDoesNotRetry(t *testing.T) {
	e, f, worker, calls := realPortalWorkerFixture(t, true)
	if _, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); err != nil {
		t.Fatal(err)
	}
	ids, _ := e.Store.QueuedPortalJobIDs(t.Context(), 1)
	if err := worker.Process(t.Context(), ids[0]); err == nil {
		t.Fatal("unreachable portal succeeded")
	}
	status, err := e.Store.PortalSearchStatus(t.Context(), f.Command.TokenID, f.Command.ProfileID, f.Command.RequestKey, e.Now)
	if err != nil || status.Status != "FAILED" {
		t.Fatalf("status=%+v %v", status, err)
	}
	requirePortalState(t, e, "failed")
	if err := worker.Process(t.Context(), ids[0]); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("terminal failure retried")
	}
}

func TestPortalDispatchRechecksScope(t *testing.T) {
	for name, change := range map[string]string{
		"revoked":                  `DELETE FROM "PersonalToken" WHERE id='portal-token'`,
		"read-only":                `UPDATE "PersonalToken" SET "readOnly"=true`,
		"expired":                  `UPDATE "PersonalToken" SET "expiresAt"='2020-01-01T00:00:00Z'`,
		"no receipt":               `DELETE FROM "MobileRequest"`,
		"changed job":              `UPDATE "Job" SET key='search:another'`,
		"disabled":                 `UPDATE "Setting" SET value='{}' WHERE key='portals'`,
		"withdrawn":                `INSERT INTO "PortalCatalog" (id,withdrawn) VALUES (1,'[{"id":"FREEHIRE","withdrawnAt":"2026-12-27T12:00:00Z"}]')`,
		"missing withdrawal date":  `INSERT INTO "PortalCatalog" (id,withdrawn) VALUES (1,'[{"id":"FREEHIRE"}]')`,
		"malformed saved settings": `UPDATE "Setting" SET value='invalid' WHERE key='portals'`,
		"incorrect field case":     `UPDATE "Setting" SET value='{"FREEHIRE":{"ON":true}}' WHERE key='portals'`,
		"unsupported":              `UPDATE "Setting" SET value='{"FREEHIRE":{"on":true},"OTHER":{"on":true}}' WHERE key='portals'`,
	} {
		t.Run(name, func(t *testing.T) {
			e, f, worker, calls := realPortalWorkerFixture(t, false)
			if _, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); err != nil {
				t.Fatal(err)
			}
			ids, err := e.Store.QueuedPortalJobIDs(t.Context(), 1)
			if err != nil || len(ids) != 1 {
				t.Fatalf("queue: %v %v", ids, err)
			}
			e.Exec(change)
			if err := worker.Process(t.Context(), ids[0]); err != nil {
				t.Fatal(err)
			}
			var status string
			if err := e.DB.QueryRow(`SELECT status FROM "Job"`).Scan(&status); err != nil || status != "FAILED" || calls.Load() != 0 {
				t.Fatalf("status=%s calls=%d err=%v", status, calls.Load(), err)
			}
		})
	}
}
