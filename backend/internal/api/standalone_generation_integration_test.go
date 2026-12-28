//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
)

func TestStandaloneUnitGenerationSurvivesCancelledClient(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	requestStarted := make(chan struct{}, 1)
	releaseProvider := make(chan struct{})
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/version" {
			requestStarted <- struct{}{}
			_ = json.NewEncoder(w).Encode(map[string]string{"other": "unsupported"})
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		select {
		case <-releaseProvider:
		case <-t.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"text":"Completed independently"}`}, "finish_reason": "stop"}}})
	}))
	defer provider.Close()
	for key, value := range map[string]string{"provider": "LOCAL", "baseUrl": provider.URL, "model": "qwen-fixture", "strict": "true"} {
		e.database.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES (?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value, e.database.Now)
	}
	factory, err := ai.NewUnitFactory(e.database.Store, testSecret, "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	factory.Getenv = func(name string) string { return "" }
	if _, err := factory.Ready(t.Context()); err != nil {
		t.Fatal(err)
	}
	worker, err := jobs.NewUnitWorker(e.database.Store, factory.Generate, 1, 2*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := worker.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	e.server.config.GoRegenerationEnabled = true
	e.server.config.DocumentRegeneration = true
	if err := WithUnitWorker(t.Context(), worker)(e.server); err != nil {
		t.Fatal(err)
	}
	token := e.issueWorkerToken(t)
	if r := e.request(t, "GET", "/api/mobile/v1/session", nil, bearer(token)); r.Code != 200 || !decodeBody[sessionResponse](t, r).Capabilities["documents.regenerateUnit"] {
		t.Fatal("independent unit capability was not enabled after provider readiness")
	}
	document, err := e.database.Store.GetDocument(t.Context(), "app-sent", "profile-1", "RESUME")
	if err != nil {
		t.Fatal(err)
	}
	transport := httptest.NewTLSServer(e.server)
	defer transport.Close()
	body, _ := json.Marshal(startRegenerationRequest{UnitID: "summary", ExpectedDocumentRevision: document.UpdatedAt.UTC().Format(time.RFC3339Nano)})
	ctx, cancel := context.WithCancel(context.Background())
	endpoint := transport.URL + "/api/mobile/v1/applications/app-sent/documents/RESUME/regenerations?profileId=profile-1"
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", "cancelled-client-scenario")
	request.Header.Set("Content-Type", "application/json")
	response, err := transport.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	var started regenerationProjection
	if response.StatusCode != 202 || json.Unmarshal(payload, &started) != nil {
		t.Fatalf("start = %d %s", response.StatusCode, payload)
	}
	select {
	case <-requestStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("provider was not discovered")
	}
	cancel()
	var phase string
	if err := e.database.DB.QueryRow(testSQLParam(`SELECT phase FROM "MobileRegenerationAttempt" WHERE "jobId"=?`), started.JobID).Scan(&phase); err != nil {
		t.Fatal(err)
	}
	if phase != "PROVIDER_STARTED" {
		t.Fatalf("provider discovery was not reserved first: %s", phase)
	}
	close(releaseProvider)
	var status string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if err := e.database.DB.QueryRow(testSQLParam(`SELECT status FROM "Job" WHERE id=?`), started.JobID).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "DONE" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status != "DONE" {
		t.Fatalf("cancelled request left job %s", status)
	}
	document, err = e.database.Store.GetDocument(t.Context(), "app-sent", "profile-1", "RESUME")
	if err != nil {
		t.Fatal(err)
	}
	if document.Units[0].Text != "Completed independently" {
		t.Fatalf("document text = %+v", document.Units[0])
	}
	replay := e.request(t, "POST", "/api/mobile/v1/applications/app-sent/documents/RESUME/regenerations?profileId=profile-1", string(body), map[string]string{"Authorization": "Bearer " + token, "Idempotency-Key": "cancelled-client-scenario"})
	if replay.Code != 200 || replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay = %d, %s", replay.Code, replay.Header())
	}
	var versionCount int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "DocumentVersion" WHERE "documentId"='doc-resume' AND cause='REGENERATED'`).Scan(&versionCount); err != nil {
		t.Fatal(err)
	}
	if versionCount != 1 {
		t.Fatalf("duplicate request wrote %d versions", versionCount)
	}
	other := e.issueToken(t, false)
	otherPath := "/api/mobile/v1/applications/app-sent/documents/RESUME/regenerations/" + started.JobID + "?profileId=profile-1&unitId=summary"
	if other := e.request(t, "GET", otherPath, nil, bearer(other)); other.Code != 404 {
		t.Fatalf("another token read this job: %d", other.Code)
	}
	if replay.Body.Len() == 0 || bytes.Contains(replay.Body.Bytes(), []byte("Current summary")) || bytes.Contains(replay.Body.Bytes(), []byte("Completed independently")) {
		t.Fatal("job status exposed document text")
	}
}

func testSQLParam(query string) string {
	if os.Getenv("DOSSIER_TEST_POSTGRES_URL") != "" {
		return strings.Replace(query, "?", "$1", 1)
	}
	return query
}
