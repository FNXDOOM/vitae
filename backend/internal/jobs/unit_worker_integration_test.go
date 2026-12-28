//go:build integration

package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func workerJobFixture(t *testing.T, key string, behavior func(*int32) func(http.ResponseWriter, *http.Request)) (*storetest.Env, store.UnitStartResult, *jobs.UnitWorker, *int32) {
	t.Helper()
	e := storetest.New(t)
	e.SeedDocuments()
	e.Exec(`INSERT INTO "PersonalToken" (id,name,hash,"passwordFingerprint","readOnly","createdAt") VALUES (?, 'Unit worker', '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef','fixture',FALSE,?)`, key+"-token", e.Now)
	var calls int32
	server := httptest.NewServer(http.HandlerFunc(behavior(&calls)))
	t.Cleanup(server.Close)
	for setting, value := range map[string]string{"provider": "LOCAL", "baseUrl": server.URL, "model": "qwen-fixture", "strict": "true"} {
		e.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES (?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, setting, value, e.Now)
	}
	factory, err := ai.NewUnitFactory(e.Store, "abcdefghijkl0123456789abcdefghijkl", "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	factory.Getenv = func(name string) string { return "" }
	worker, err := jobs.NewUnitWorker(e.Store, factory.Generate, 1, 5*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	document, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	start, err := e.Store.StartUnitRegeneration(t.Context(), store.UnitStartRequest{
		Scope:            domain.UnitRegenerationScope{ProfileID: "profile-1", ApplicationID: "app-sent", TokenID: key + "-token", UnitID: "summary", Kind: domain.DocumentKindResume},
		ExpectedRevision: document.UpdatedAt.UTC().Format(time.RFC3339Nano), IdempotencyKey: key + "-idem-key-123456", Now: e.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return e, start, worker, &calls
}

func TestUnitWorkerAndBackgroundQueueFinishRealGeneration(t *testing.T) {
	urlCalls := &atomic.Int32{}
	e, started, worker, calls := workerJobFixture(t, "worker-success", func(calls *int32) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(calls, 1)
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/version" {
				_ = json.NewEncoder(w).Encode(map[string]string{"other": "unsupported"})
				return
			}
			urlCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"text":"Improved summary"}`}, "finish_reason": "stop"}}})
		}
	})
	if err := worker.Process(t.Context(), started.JobID); err != nil {
		t.Fatal(err)
	}
	document, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || document.Units[0].Text != "Improved summary" {
		t.Fatalf("document = %+v, %v", document, err)
	}
	status, err := e.Store.UnitRegenerationStatus(t.Context(), domain.UnitRegenerationScope{JobID: started.JobID, ProfileID: "profile-1", ApplicationID: "app-sent", TokenID: "worker-success-token", UnitID: "summary", Kind: domain.DocumentKindResume}, e.Now.Add(time.Second))
	if err != nil || status.Status != "DONE" || status.Outcome == nil || *status.Outcome != "rewritten" {
		t.Fatalf("status = %+v, %v", status, err)
	}
	if atomic.LoadInt32(calls) != 2 || urlCalls.Load() != 1 {
		t.Fatalf("provider calls = %d", *calls)
	}
}

func TestUnitWorkerConcurrentClaimProducesOneResult(t *testing.T) {
	e, started, worker, _ := workerJobFixture(t, "worker-race", func(calls *int32) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(calls, 1)
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/version" {
				_ = json.NewEncoder(w).Encode(map[string]string{"other": "unsupported"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"text":"Exactly once"}`}, "finish_reason": "stop"}}})
		}
	})
	results := make(chan error, 2)
	go func() { results <- worker.Process(context.Background(), started.JobID) }()
	go func() { results <- worker.Process(context.Background(), started.JobID) }()
	for i := 0; i < 2; i++ {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	var count int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "DocumentVersion" WHERE "documentId"='doc-resume' AND cause='REGENERATED'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("regenerated versions = %d, want exactly one", count)
	}
}

func TestUnitWorkerShutdownQuarantinesDispatchedAttempt(t *testing.T) {
	dispatched := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	e, started, worker, calls := workerJobFixture(t, "worker-shutdown", func(calls *int32) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/version" {
				_ = json.NewEncoder(w).Encode(map[string]string{"other": "unsupported"})
				return
			}
			atomic.AddInt32(calls, 1)
			select {
			case dispatched <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}
	})
	lifetime, stop := context.WithCancel(t.Context())
	defer stop()
	if err := worker.Start(lifetime, jobs.EnabledQueues{Units: true}); err != nil {
		t.Fatal(err)
	}
	worker.Wake()
	select {
	case <-dispatched:
	case <-time.After(10 * time.Second):
		t.Fatal("no provider request")
	}
	stop()
	if worker.Running() {
		t.Fatal("worker accepted work during shutdown")
	}
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	var phase string
	if err := e.DB.QueryRow(scoreSQLBinder(`SELECT phase FROM "MobileRegenerationAttempt" WHERE "jobId"=?`), started.JobID).Scan(&phase); err != nil || phase != "QUARANTINED" {
		t.Fatalf("interrupted attempt: %s %v", phase, err)
	}
	if err := worker.Start(t.Context(), jobs.EnabledQueues{Units: true}); err != nil {
		t.Fatal("reacquire released lease", err)
	}
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if atomic.LoadInt32(calls) != 1 {
		t.Fatal("repeated provider request")
	}
}

func TestUnitWorkerInterruptedCallCannotCompleteAsSuccess(t *testing.T) {
	e, started, worker, calls := workerJobFixture(t, "worker-interrupted", func(calls *int32) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(calls, 1)
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/api/version" {
				_ = json.NewEncoder(w).Encode(map[string]string{"other": "unsupported"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{"message": "fixture unavailable"}})
		}
	})
	err := worker.Process(t.Context(), started.JobID)
	if err == nil {
		t.Fatal("interrupted provider was treated as successful")
	}
	var provider *ai.ProviderError
	if !errors.As(err, &provider) {
		t.Fatalf("provider error = %v", err)
	}
	status, readErr := e.Store.UnitRegenerationStatus(t.Context(), domain.UnitRegenerationScope{JobID: started.JobID, ProfileID: "profile-1", ApplicationID: "app-sent", TokenID: "worker-interrupted-token", UnitID: "summary", Kind: domain.DocumentKindResume}, e.Now.Add(time.Second))
	if readErr != nil {
		t.Fatal(readErr)
	}
	if !status.OutcomeUnknown || status.Status != "FAILED" {
		t.Fatalf("status = %+v", status)
	}
	doc, _ := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if doc.Units[0].Text != "Current summary" {
		t.Fatalf("failed provider changed document: %+v", doc.Units)
	}
	if atomic.LoadInt32(calls) != 2 {
		t.Fatalf("failed request was retried: %d calls", *calls)
	}
}
