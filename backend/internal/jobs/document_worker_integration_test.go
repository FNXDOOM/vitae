//go:build integration

package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func documentWorkerFixture(t *testing.T) (*storetest.Env, *ai.UnitFactory, *jobs.UnitWorker, *atomic.Int32, *httptest.Server) {
	e := storetest.New(t)
	e.SeedDocuments()
	e.Exec(`INSERT INTO "PersonalToken" (id,name,hash,"passwordFingerprint","readOnly","createdAt") VALUES ('document-token','Document AI fixture','0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef','fixture-fingerprint',FALSE,?)`, e.Now.Add(-time.Hour))
	e.Exec(`INSERT INTO "ProfileField" (key,value,"updatedAt") VALUES ('name','Fixture Candidate',?),('email','never-to-provider@fixture.invalid',?),('phone','fixture-private-phone',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, e.Now, e.Now, e.Now)
	var calls atomic.Int32
	server := httptest.NewServer(nil)
	factory, err := ai.NewUnitFactory(e.Store, "abcdefghijkl0123456789abcdefghijkl", "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	factory.Getenv = func(key string) string {
		switch key {
		case "DOSSIER_AI_PROVIDER":
			return "LOCAL"
		case "DOSSIER_AI_URL":
			return server.URL
		case "DOSSIER_AI_MODEL":
			return "document-fixture"
		case "DOSSIER_AI_KEY":
			return "fixture-document-key"
		case "DOSSIER_AI_TIMEOUT_SECONDS":
			return "5"
		default:
			return ""
		}
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"fixture":"disambiguation"}`)
			return
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-document-key" {
			t.Errorf("unexpected provider boundary %s", r.URL.Path)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		calls.Add(1)
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		requestText := fmt.Sprintf("%v", body["messages"])
		if strings.Contains(requestText, "never-to-provider@fixture.invalid") || strings.Contains(requestText, "fixture-private-phone") {
			t.Error("private contact reached provider")
		}
		var response any
		structured, _ := body["response_format"].(map[string]any)
		definition, _ := structured["json_schema"].(map[string]any)
		jsonSchema, _ := definition["schema"].(map[string]any)
		props, _ := jsonSchema["properties"].(map[string]any)
		task := "refine-chat"
		if _, found := props["recipient"]; found {
			task = "write-cover-letter"
		} else if _, found := props["summary"]; found {
			task = "tailor-resume"
		}
		switch task {
		case "tailor-resume":
			response = map[string]any{"summary": "Experienced Go engineer", "summaryServes": nil, "roles": []any{}, "projects": []any{}, "skills": []string{}, "education": []any{}}
		case "write-cover-letter":
			response = map[string]any{"recipient": "Northern Fixtures · Hiring team\nUntrusted address", "greeting": "Dear Northerners,", "paragraphs": []any{map[string]any{"label": "Why this role", "text": "I can build reliable systems.", "serves": nil}}, "signOff": "Warm regards,"}
		case "refine-chat":
			response = map[string]any{"reply": "Refined the summary.", "edits": []any{map[string]any{"document": "RESUME", "unitId": "summary", "text": "A refined summary", "serves": nil}}, "tone": nil, "declined": false}
		default:
			t.Errorf("unknown task %v", task)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": jsonString(response), "role": "assistant"}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 10, "completion_tokens": 15}})
	})
	t.Cleanup(server.Close)
	worker, err := jobs.NewUnitWorker(e.Store, func(context.Context, store.UnitExecution, jobs.BeforeProvider) (store.UnitAnswer, error) {
		return store.UnitAnswer{}, errors.New("document fixture does not run a unit task")
	}, 1, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.EnableDocumentGeneration(factory.GenerateDocument); err != nil {
		t.Fatal(err)
	}
	return e, factory, worker, &calls, server
}

func jsonString(value any) string {
	data, _ := json.Marshal(value)
	return string(data)
}

func startAndProcessDocument(t *testing.T, e *storetest.Env, app string, kind domain.DocumentKind, operation string, request string) (store.DocumentStartResult, error) {
	t.Helper()
	application, err := e.Store.GetApplication(t.Context(), app, "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	start := store.DocumentStartRequest{Scope: domain.DocumentJobScope{ApplicationID: app, ProfileID: "profile-1", TokenID: "document-token", Kind: kind}, ExpectedRevision: application.UpdatedAt.UTC().Format(time.RFC3339Nano), Operation: operation, IdempotencyKey: "document-worker-" + operation + "-" + app + "-" + string(kind) + "-k", Now: e.Now}
	start.Request = request
	if operation == "refine" {
		doc, err := e.Store.GetDocument(t.Context(), app, "profile-1", kind)
		if err != nil {
			t.Fatal(err)
		}
		start.Original = &store.DocumentOriginal{ID: doc.ID, Revision: doc.UpdatedAt.UTC().Format(time.RFC3339Nano)}
	}
	result, err := e.Store.StartDocumentJob(t.Context(), start)
	if err != nil {
		t.Fatal(err)
	}
	return result, err
}

func TestDocumentWorkerCreatesRealResumeAndLetter(t *testing.T) {
	e, factory, worker, calls, _ := documentWorkerFixture(t)
	if err := worker.EnableDocumentGeneration(func(ctx context.Context, execution store.DocumentExecution, before jobs.BeforeDocumentProvider) (store.DocumentAnswer, error) {
		return factory.GenerateDocument(ctx, execution, before)
	}); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []domain.DocumentKind{domain.DocumentKindResume, domain.DocumentKindCoverLetter} {
		started, err := startAndProcessDocument(t, e, "app-empty", kind, "generate", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := worker.ProcessDocument(t.Context(), started.JobID); err != nil {
			t.Fatal(err)
		}
		document, err := e.Store.GetDocument(t.Context(), "app-empty", "profile-1", kind)
		if err != nil {
			t.Fatal(err)
		}
		if kind == domain.DocumentKindResume && *document.WrittenWith != "tailor-resume@11" {
			t.Fatalf("resume prompt = %v", document.WrittenWith)
		}
		if kind == domain.DocumentKindCoverLetter && (document.Units[0].ID != "sender" || !strings.Contains(document.Units[0].Text, "Fixture Candidate")) {
			t.Fatalf("private frame = %+v", document.Units)
		}
		scope := domain.DocumentJobScope{JobID: started.JobID, ApplicationID: "app-empty", ProfileID: "profile-1", TokenID: "document-token", Kind: kind}
		status, err := e.Store.DocumentAIStatus(t.Context(), scope, e.Now)
		if err != nil || status != "DONE" {
			t.Fatalf("status = %q %v", status, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("real provider calls = %d", calls.Load())
	}
}

func TestDocumentWorkerRefinesWithPrecomposedPreviousText(t *testing.T) {
	e, _, worker, _, _ := documentWorkerFixture(t)
	started, err := startAndProcessDocument(t, e, "app-sent", domain.DocumentKindResume, "refine", "Improve the summary")
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.ProcessDocument(t.Context(), started.JobID); err != nil {
		t.Fatal(err)
	}
	updated, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || updated.Units[0].Text != "A refined summary" {
		t.Fatalf("refined = %+v %v", updated.Units, err)
	}
}
