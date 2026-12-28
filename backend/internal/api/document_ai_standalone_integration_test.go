//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
)

func TestStandaloneDocumentGenerationSurvivesCancelledClient(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	requestStarted := make(chan struct{}, 1)
	releaseProvider := make(chan struct{})
	var completed int
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/version" {
			select {
			case requestStarted <- struct{}{}:
			default:
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"other": "local-last"})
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
		completed++
		answer := `{"summary":"Written after client disconnect","summaryServes":null,"roles":[],"projects":[],"skills":[],"education":[]}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": answer}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 1, "completion_tokens": 2}})
	}))
	defer provider.Close()
	e.database.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES ('baseUrl',?,?),('provider','LOCAL',?),('model','document-loopback',?)`, provider.URL, e.database.Now, e.database.Now, e.database.Now)
	factory, err := ai.NewUnitFactory(e.database.Store, testSecret, "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	factory.Getenv = func(name string) string { return "" }
	worker, err := jobs.NewUnitWorker(e.database.Store, factory.Generate, 1, 2*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.EnableDocumentGeneration(factory.GenerateDocument); err != nil {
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
	e.server.config.IndependentDocumentAI = true
	if err := WithUnitWorker(t.Context(), worker)(e.server); err != nil {
		t.Fatal(err)
	}
	token := e.issueWorkerToken(t)
	if session := e.request(t, http.MethodGet, "/api/mobile/v1/session", nil, bearer(token)); session.Code != 200 || !decodeBody[sessionResponse](t, session).Capabilities["documents.generate"] {
		t.Fatal("document worker capability was not enabled")
	}
	application, err := e.database.Store.GetApplication(t.Context(), "app-empty", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"operation": "generate", "expectedApplicationRevision": application.UpdatedAt.UTC().Format(time.RFC3339Nano), "original": nil})
	transport := httptest.NewTLSServer(e.server)
	defer transport.Close()
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, transport.URL+"/api/mobile/v1/applications/app-empty/documents/RESUME/ai?profileId=profile-1", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", "document-cancel-journey")
	request.Header.Set("Content-Type", "application/json")
	response, err := transport.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var started documentAIStatus
	payload, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != 202 || json.Unmarshal(payload, &started) != nil {
		t.Fatalf("accepted = %d %s %v", response.StatusCode, payload, err)
	}
	select {
	case <-requestStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not begin")
	}
	cancel()
	for i := 0; i < 100; i++ {
		var phase string
		if err := e.database.DB.QueryRow(testSQLParam(`SELECT phase FROM "MobileRegenerationAttempt" WHERE "jobId"=?`), started.JobID).Scan(&phase); err != nil {
			t.Fatal(err)
		}
		if phase == "PROVIDER_STARTED" {
			break
		}
		if i == 99 {
			t.Fatal("provider started marker missing")
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(releaseProvider)
	for i := 0; i < 200; i++ {
		var saved int
		if err := e.database.DB.QueryRow(testSQLParam(`SELECT count(*) FROM "Job" WHERE id=? AND status='DONE'`), started.JobID).Scan(&saved); err != nil {
			t.Fatal(err)
		}
		if saved == 1 {
			break
		}
		if i == 199 {
			t.Fatal("background job did not complete")
		}
		time.Sleep(10 * time.Millisecond)
	}
	document, err := e.database.Store.GetDocument(t.Context(), "app-empty", "profile-1", domain.DocumentKindResume)
	if err != nil || document.Units[0].Text != "Written after client disconnect" {
		t.Fatalf("saved = %+v %v", document, err)
	}
	if completed != 1 {
		t.Fatalf("provider completed %d times", completed)
	}
	replay := e.request(t, http.MethodPost, "/api/mobile/v1/applications/app-empty/documents/RESUME/ai?profileId=profile-1", string(body), map[string]string{"Authorization": "Bearer " + token, "Idempotency-Key": "document-cancel-journey"})
	if replay.Code != 200 || replay.Header().Get("Idempotency-Replayed") != "true" || decodeBody[documentAIStatus](t, replay).JobID != started.JobID {
		t.Fatalf("replay = %d %s", replay.Code, replay.Body)
	}
	otherToken := e.issueToken(t, false)
	other := e.request(t, http.MethodGet, "/api/mobile/v1/applications/app-empty/documents/RESUME/ai/"+started.JobID+"?profileId=profile-1", nil, bearer(otherToken))
	if other.Code != 404 {
		t.Fatalf("cross-token status = %d", other.Code)
	}
}
