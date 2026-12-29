//go:build integration

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
)

// The provider deliberately suggests an unrelated edit and a global tone
// change. A targeted request must reject both, even on a valid response.
func enableTargetedFixture(t *testing.T, e *testAPI) *atomic.Int32 {
	t.Helper()
	var calls atomic.Int32
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/version" {
			_, _ = io.WriteString(w, `{"fixture":"local"}`)
			return
		}
		if r.URL.Path != "/v1/chat/completions" {
			t.Error("unexpected provider route")
			w.WriteHeader(404)
			return
		}
		calls.Add(1)
		raw, err := io.ReadAll(r.Body)
		if err != nil || strings.Contains(string(raw), "Led Go projects") || !strings.Contains(string(raw), "Only edit the selected unit") || !strings.Contains(string(raw), "Shorten this summary") {
			t.Error("incorrect provider scope")
		}
		answer := `{"reply":"Shortened the summary.","edits":[{"document":"RESUME","unitId":"summary","text":"Short summary","serves":null},{"document":"RESUME","unitId":"experience:1","text":"Wrong part","serves":null}],"tone":"DIRECT","declined":false}`
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": answer}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 2, "completion_tokens": 3}})
	}))
	t.Cleanup(fixture.Close)
	e.database.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES ('baseUrl',?,?),('provider','LOCAL',?),('model','document-loopback',?)`, fixture.URL, e.database.Now, e.database.Now, e.database.Now)
	factory, err := ai.NewUnitFactory(e.database.Store, testSecret, "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	factory.Getenv = func(string) string { return "" }
	factory.TargetedRefinement = true
	worker, err := jobs.NewUnitWorker(e.database.Store, factory.Generate, 1, 20*time.Millisecond)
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
	e.server.config.DocumentChat = true
	e.server.config.GoRegenerationEnabled = true
	e.server.config.IndependentDocumentAI = true
	e.server.config.TargetedRefinement = true
	if err := WithUnitWorker(t.Context(), worker)(e.server); err != nil {
		t.Fatal(err)
	}
	return &calls
}

func TestStandaloneTargetedRefinement(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	calls := enableTargetedFixture(t, e)
	token := e.issueWorkerToken(t)
	reader := e.issueToken(t, true)
	const path = "/api/mobile/v1/applications/app-sent/documents/RESUME/ai?profileId=profile-1"
	app, err := e.database.Store.GetApplication(t.Context(), "app-sent", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	e.database.Exec(`UPDATE "Application" SET tone='WARM' WHERE id='app-sent'`)
	body := map[string]any{"operation": "refineUnit", "targetUnitId": "summary", "expectedApplicationRevision": app.UpdatedAt.UTC().Format(time.RFC3339Nano), "original": map[string]string{"id": "doc-resume", "revision": regenerationIntegrationRevision(t, e, "app-sent", "profile-1", domain.DocumentKindResume)}, "request": "Shorten this summary"}
	post := func(token string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		h := bearer(token)
		h["Idempotency-Key"] = "targeted-request-123"
		r := e.request(t, "POST", path, body, h)
		if r.Code != want {
			t.Fatalf("targeted request: %d want %d: %s", r.Code, want, r.Body)
		}
		return r
	}
	e.server.config.TargetedRefinement = false
	post(token, body, 404)
	e.server.config.TargetedRefinement = true
	post(reader, body, 403)
	for _, pair := range []struct {
		token   string
		allowed bool
	}{{reader, false}, {token, true}} {
		session := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, bearer(pair.token)))
		if session.Capabilities["documents.refineUnit"] != pair.allowed {
			t.Fatal("target capability")
		}
	}
	for _, bad := range []any{nil, "", "custom-entry:1", "publication:x", "certification:x", 123} {
		body["targetUnitId"] = bad
		post(token, body, 400)
	}
	body["targetUnitId"] = "missing"
	post(token, body, 409)
	body["targetUnitId"] = "summary"
	body["operation"] = "refine"
	post(token, body, 400)
	body["operation"] = "refineUnit"
	raw, _ := json.Marshal(body)
	post(token, `{"target\u0055nitId":"experience:1",`+string(raw[1:]), 400)
	if calls.Load() != 0 {
		t.Fatal("provider received refused requests")
	}
	started := decodeBody[documentAIStatus](t, post(token, body, 202))
	body["targetUnitId"] = "experience:1"
	post(token, body, 409)
	body["targetUnitId"] = "summary"
	scope := domain.DocumentJobScope{JobID: started.JobID, ProfileID: "profile-1", ApplicationID: "app-sent", TokenID: regenerationIntegrationTokenID(t, e, token), Kind: domain.DocumentKindResume}
	deadline := time.Now().Add(10 * time.Second)
	for {
		status, err := e.database.Store.DocumentAIStatus(t.Context(), scope, e.database.Now)
		if err != nil || status == "FAILED" || status == "UNKNOWN" || time.Now().After(deadline) {
			t.Fatal("targeted status", status, err)
		}
		if status == "DONE" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r := post(token, body, 200); r.Header().Get("Idempotency-Replayed") != "true" || decodeBody[documentAIStatus](t, r).JobID != started.JobID {
		t.Fatal("lost replay")
	}
	doc, err := e.database.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || calls.Load() != 1 || len(doc.Units) != 2 || doc.Units[0].Text != "Short summary" || doc.Units[1].Text != "Led Go projects" {
		t.Fatal("incorrect document or duplicate dispatch", err)
	}
	var ok bool
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "ChatMessage" c JOIN "Application" a ON a.id=c."applicationId" WHERE c.role='USER' AND c."targetUnit"='Summary' AND a.tone='WARM')`).Scan(&ok); err != nil || !ok {
		t.Fatal("lost target or changed tone", err)
	}
}
