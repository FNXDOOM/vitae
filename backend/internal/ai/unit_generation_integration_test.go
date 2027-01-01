//go:build integration

package ai_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestFactoryGeneratesThroughRealLoopbackProvider(t *testing.T) {
	e := storetest.New(t)
	e.SeedDocuments()
	e.Exec(`INSERT INTO "ProfileField" (key,value,"updatedAt") VALUES
		('name','Fixture Candidate',?),('email','private-contact@fixture.invalid',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, e.Now, e.Now)
	var discovered, completed atomic.Int32
	reserved := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/version" && r.Header.Get("Authorization") != "Bearer fixture-test-key" {
			t.Errorf("request was sent without the scoped fixture authorization")
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/version":
			discovered.Add(1)
			if !reserved {
				t.Errorf("local model discovery ran before provider reservation")
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"other": "unsupported-protocol"})
		case "/v1/chat/completions":
			completed.Add(1)
			if !reserved {
				t.Errorf("completion ran before provider reservation")
			}
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			if body["model"] != "qwen-fixture" || body["temperature"] != .2 {
				t.Errorf("provider request did not preserve model/creativity")
			}
			messages := body["messages"].([]any)
			system := messages[0].(map[string]any)["content"].(string)
			if strings.Contains(system, "private-contact@fixture.invalid") {
				t.Error("contact data reached provider")
			}
			if !strings.Contains(system, "Keep every timeline exact.") || strings.Contains(system, "Earlier guidance.") || strings.Contains(system, "Do not disclose.") {
				t.Errorf("wrong custom guidance")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"choices": []any{map[string]any{"message": map[string]string{"content": `{"text":"Go work with 37% improvement."}`, "role": "assistant"}, "finish_reason": "stop"}},
				"usage":   map[string]int{"prompt_tokens": 7, "completion_tokens": 9},
			})
		default:
			t.Errorf("unexpected provider path: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	for key, value := range map[string]string{
		"provider": "LOCAL", "baseUrl": server.URL, "model": "qwen-fixture", "creativity": "FAITHFUL", "strict": "true",
		"guidance": `{"regenerate-unit":{"text":"Earlier guidance.","from":2},"future":{"text":"Do not disclose.","from":1}}`,
	} {
		e.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES (?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value, e.Now)
	}
	const session = "web_0123456789abcdef0123456789abcdef"
	if err := e.Store.StartWebSession(t.Context(), session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	view, _, err := e.Store.WritingGuidance(t.Context(), session, "", ai.GuidanceCatalog(), nil, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	change := &domain.GuidanceEdit{Revision: view.Revision, Key: "regenerate-unit", Confirm: true, Text: json.RawMessage(`"Keep every timeline exact."`)}
	if _, replay, err := e.Store.WritingGuidance(t.Context(), session, "loopback-guidance-edit", ai.GuidanceCatalog(), change, e.Now); err != nil || replay {
		t.Fatal("save guidance", err, replay)
	}
	if err := e.Store.EndWebSession(t.Context(), session); err != nil {
		t.Fatal(err)
	}
	factory, err := ai.NewUnitFactory(e.Store, "abcdefghijkl0123456789abcdefghijkl", "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	factory.Getenv = func(name string) string {
		if name == "DOSSIER_AI_PROVIDER" {
			return "local"
		}
		if name == "DOSSIER_AI_URL" {
			return server.URL
		}
		if name == "DOSSIER_AI_KEY" {
			return "fixture-test-key"
		}
		if name == "DOSSIER_AI_TIMEOUT_SECONDS" {
			return "5"
		}
		return ""
	}
	document, _ := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	execution := store.UnitExecution{
		Scope: domain.UnitRegenerationScope{ApplicationID: "app-sent", ProfileID: "profile-1", TokenID: "token-1", UnitID: "summary", Kind: domain.DocumentKindResume},
		From:  "Current summary", Units: document.Units, Tone: "DIRECT", Revision: 1, ProfileID: "profile-1",
	}
	response, err := factory.Generate(t.Context(), execution, func(context.Context) error {
		if reserved {
			t.Fatal("provider was reserved twice")
		}
		reserved = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if response.Text != "Go work with 37% improvement." || response.PromptVersion != "regenerate-unit@7+own" {
		t.Fatalf("response = %+v", response)
	}
	if response.Unverified == nil || len(*response.Unverified) != 1 || (*response.Unverified)[0] != "37%" {
		t.Fatalf("fact guard = %v", response.Unverified)
	}
	if discovered.Load() != 1 || completed.Load() != 1 || !reserved {
		t.Fatalf("discovery/completion/reservation = %d/%d/%v", discovered.Load(), completed.Load(), reserved)
	}
	var task, provider, model string
	var input, output int
	if err := e.DB.QueryRow(`SELECT task,provider,model,"inputTokens","outputTokens" FROM "AiUsage"`).Scan(&task, &provider, &model, &input, &output); err != nil {
		t.Fatal(err)
	}
	if task != "regenerate-unit" || provider != "LOCAL" || model != "qwen-fixture" || input != 7 || output != 9 {
		t.Fatalf("usage = %s, %s, %s %d/%d", task, provider, model, input, output)
	}
}
