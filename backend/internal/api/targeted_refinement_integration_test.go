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
	return enableComposerFixture(t, e, false)
}

func enableComposerFixture(t *testing.T, e *testAPI, questions bool) *atomic.Int32 {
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
		if strings.Contains(string(raw), "You judge how well a job posting") {
			if err != nil || strings.Contains(string(raw), "PRIVATE-") || !strings.Contains(string(raw), "Design tools") {
				t.Error("incorrect scoring context")
			}
			answer := `{"requirements":[{"line":0,"kind":"must","covered":true,"evidence":"Your portfolio","skill":"Design"},{"line":1,"kind":"nice","covered":false,"evidence":"","skill":"Dutch"}],"work":{"level":3,"reason":"Design experience"},"extra":{"level":1,"reason":""},"education":{"level":2,"reason":""},"seniority":{"fit":"fits","reason":""},"location":{"fit":"fits","reason":""},"thin":false}`
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": answer}, "finish_reason": "stop"}}})
			return
		}
		if strings.Contains(string(raw), "You write one short email") {
			if err != nil || strings.Contains(string(raw), "PRIVATE-") || strings.Contains(string(raw), "@example.invalid") || !strings.Contains(string(raw), "The candidate:") {
				t.Error("message prompt privacy")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"subject":" Checking in ","body":" Any news? "}`}, "finish_reason": "stop"}}})
			return
		}
		if strings.Contains(string(raw), "You write a short checklist") {
			if err != nil || strings.Contains(string(raw), "PRIVATE-") || !strings.Contains(string(raw), "The interview: round ") {
				t.Error("incorrect interview prompt")
			}
			answer := `{"items":[{"text":" ","why":"ignore"},{"text":" Review the job ","why":" From the posting "},{"text":"Practice","why":""},{"text":"Read","why":""},{"text":"Check","why":""},{"text":"Plan","why":""},{"text":"Ask","why":""},{"text":"Extra","why":""}]}`
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": answer}, "finish_reason": "stop"}}})
			return
		}
		if strings.Contains(string(raw), "Shorten these drafts together") {
			for _, private := range []string{"PRIVATE-FRAME", "private@example.invalid", "PRIVATE-NOTE", "PRIVATE-LINE"} {
				if strings.Contains(string(raw), private) {
					t.Error("private metadata in group prompt")
				}
			}
			if !strings.Contains(string(raw), "Original body") && !strings.Contains(string(raw), "Updated body") {
				t.Error("missing email body")
			}
			for _, required := range []string{"First paragraph", "Original summary", "Earlier request"} {
				if !strings.Contains(string(raw), required) {
					t.Error("missing approved group context", required)
				}
			}
			answer := `{"reply":"Shortened all three.","edits":[{"document":"RESUME","unitId":"summary","text":"New summary"},{"document":"COVER_LETTER","unitId":"paragraph:1","text":"New paragraph"},{"document":"COVER_LETTER","unitId":"sender","text":"Changed"},{"document":"EMAIL","unitId":"to","text":"bad@example.invalid"},{"document":"EMAIL","unitId":"body","text":"New email"}],"tone":"DIRECT","declined":false}`
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": answer}, "finish_reason": "stop"}}})
			return
		}
		if strings.Contains(string(raw), "You write the email a candidate") {
			if err != nil || strings.Contains(string(raw), "PRIVATE-FRAME") || strings.Contains(string(raw), "private@example.invalid") || strings.Contains(string(raw), "Original body") || strings.Contains(string(raw), "PRIVATE-STARTUP") {
				t.Error("private data in writing prompt")
			}
			answer := `{"contactName":"Casey","contactEmail":"apply@example.invalid","greeting":"Dear Casey,","paragraphs":["Please consider my application."],"signOff":"Thanks,","subject":"Application:\n Designer"}`
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": answer}, "finish_reason": "stop"}}})
			return
		}
		if questions && strings.Contains(string(raw), "You answer a candidate's question") {
			var input struct {
				Messages []struct{ Role, Content string }
				Format   any `json:"response_format"`
			}
			if err != nil || json.Unmarshal(raw, &input) != nil || input.Format != nil || len(input.Messages) == 0 || strings.Contains(string(raw), "Current summary") || strings.Contains(string(raw), "Led Go projects") || strings.Contains(string(raw), "PRIVATE-NOTE") || strings.Contains(string(raw), "SKIP-OLD") {
				t.Error("question prompt exceeded its scope or lost history")
			} else {
				switch input.Messages[len(input.Messages)-1].Content {
				case "What should I ask at interview?":
					// The browser fixture starts a fresh discussion.
				case "What should I clarify?":
					if !strings.Contains(string(raw), "About Summary: Prior request") || !strings.Contains(string(raw), "fixture fact") {
						t.Error("missing prior message or fact")
					}
				case "How big is this team?":
					if !strings.Contains(string(raw), "About Summary: Shorten this summary") {
						t.Error("missing targeted history")
					}
				default:
					t.Error("unexpected question")
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": "  Ask about team size.  "}, "finish_reason": "stop"}}})
			return
		}
		wholeEmail := strings.Contains(string(raw), "Revise the application email")
		if wholeEmail || strings.Contains(string(raw), "Shorten the application subject") {
			if err != nil || !strings.Contains(string(raw), "Original subject") || strings.Contains(string(raw), "private@example.invalid") || strings.Contains(string(raw), "Original body") != wholeEmail {
				t.Error("email prompt exceeded target scope")
			}
			answer := `{"reply":"Updated the subject.","edits":[{"document":"EMAIL","unitId":"to","text":"bad@example.invalid"},{"document":"EMAIL","unitId":"subject","text":"New subject"},{"document":"EMAIL","unitId":"body","text":"Wrong body"}],"tone":"DIRECT","declined":false}`
			if wholeEmail {
				answer = strings.Replace(answer, "Wrong body", "Updated body", 1)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": answer}, "finish_reason": "stop"}}})
			return
		}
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
	factory.DocumentQuestions = questions
	if e.server.config.Requirements {
		e.database.Store = e.database.Store.WithRequirements(factory.RequirementScorerReady)
		e.server.store = e.database.Store
	}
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
	e.server.config.DocumentQuestions = questions
	e.server.config.DocumentAILookup = questions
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
