package ai

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProviderProtocolFixtures(t *testing.T) {
	request := CompletionRequest{Task: "regenerate-unit", System: "Fixture instructions", Schema: json.RawMessage(textUnitSchema), SchemaName: "new_text", Creativity: "FAITHFUL"}

	t.Run("Ollama schema and context", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/chat" {
				t.Errorf("path = %s", r.URL.Path)
			}
			var input map[string]any
			_ = json.NewDecoder(r.Body).Decode(&input)
			if input["think"] != false {
				t.Error("Ollama thinking setting missing")
			}
			options := input["options"].(map[string]any)
			if options["num_ctx"] != float64(16384) {
				t.Error("Ollama context missing")
			}
			if _, ok := input["format"].(map[string]any); !ok {
				t.Error("Ollama format schema missing")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"message": map[string]string{"content": `{"text":"Ollama response"}`}, "done_reason": "stop", "prompt_eval_count": 3, "eval_count": 4})
		}))
		defer server.Close()
		config := ProviderConfig{Kind: Local, BaseURL: server.URL, Model: "qwen-fixture", Timeout: time.Second}
		var prompt, completion *int
		provider := baseProvider{kind: "LOCAL", model: config.Model, timeout: config.Timeout, chat: newOllama(config), usage: func(_, _, _ string, i, o *int) { prompt, completion = i, o }}
		result, err := provider.Complete(t.Context(), request)
		if err != nil || result.Text != "Ollama response" || prompt == nil || *prompt != 3 || completion == nil || *completion != 4 {
			t.Fatalf("result = %+v, %v", result, err)
		}
	})

	t.Run("LM Studio model load", func(t *testing.T) {
		var loaded atomic.Bool
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/api/v1/models":
				_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{{"type": "llm", "key": "lm-fixture", "loaded_instances": []any{}}}})
			case "/api/v1/models/load":
				var request map[string]any
				_ = json.NewDecoder(r.Body).Decode(&request)
				if request["model"] != "lm-fixture" || request["context_length"] != float64(16384) {
					t.Errorf("model load = %#v", request)
				}
				loaded.Store(true)
			case "/v1/chat/completions":
				if !loaded.Load() {
					t.Error("chat ran before model loading")
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"text":"Loaded output"}`}, "finish_reason": "stop"}}})
			default:
				t.Errorf("unexpected provider request %s", r.URL.Path)
			}
		}))
		defer server.Close()
		config := ProviderConfig{Kind: LMStudio, BaseURL: server.URL, Model: "lm-fixture", Timeout: time.Second}
		var before bool
		result, err := (&baseProvider{kind: "LMSTUDIO", model: config.Model, timeout: config.Timeout, chat: newLMStudio(config)}).Complete(t.Context(), request)
		if err != nil || result.Text != "Loaded output" || before || !loaded.Load() {
			t.Fatalf("model loading = %+v, %v", result, err)
		}
	})

	t.Run("Anthropic structured output and cache tokens", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("X-Api-Key") != "fixture-key" || r.Header.Get("Authorization") != "" || r.Header.Get("Anthropic-Version") != "2026-10-21" {
				t.Error("unexpected Anthropic credentials")
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			config := body["output_config"].(map[string]any)
			format := config["format"].(map[string]any)
			if format["type"] != "json_schema" {
				t.Error("missing structured output contract")
			}
			if _, hasTemperature := body["temperature"]; hasTemperature {
				t.Error("Anthropic received temperature")
			}
			input := map[string]any{
				"content": []any{map[string]string{"type": "text", "text": `{"text":"Claude output"}`}}, "stop_reason": "end_turn",
				"usage": map[string]int{"input_tokens": 5, "output_tokens": 7, "cache_creation_input_tokens": 2, "cache_read_input_tokens": 1},
			}
			_ = json.NewEncoder(w).Encode(input)
		}))
		defer server.Close()
		config := ProviderConfig{Kind: Anthropic, BaseURL: server.URL, Model: "claude-fixture", APIKey: "fixture-key", Timeout: time.Second}
		var input, output *int
		provider := baseProvider{kind: "ANTHROPIC", model: config.Model, timeout: config.Timeout, chat: newAnthropic(config), usage: func(_, _, _ string, i, o *int) { input, output = i, o }}
		result, err := provider.Complete(t.Context(), request)
		if err != nil || result.Text != "Claude output" || input == nil || *input != 8 || output == nil || *output != 7 {
			t.Fatalf("Anthropic result = %+v %v", result, err)
		}
	})

	t.Run("Mistral schema fallback", func(t *testing.T) {
		var calls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			calls++
			if calls == 1 {
				w.WriteHeader(400)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"metadata": map[string]string{"raw": "The compiled grammar is too large"}}})
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["response_format"] != nil {
				t.Error("unaccepted schema was retried")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": `{"text":"Mistral output"}`}, "finish_reason": "stop"}}})
		}))
		defer server.Close()
		config := ProviderConfig{Kind: Mistral, BaseURL: server.URL + "/v1", Model: "mistral-fixture", APIKey: "fixture-key", Timeout: time.Second}
		result, err := (&baseProvider{kind: "MISTRAL", model: config.Model, timeout: config.Timeout, chat: newOpenAI(config, "test")}).Complete(t.Context(), request)
		if err != nil || result.Text != "Mistral output" || calls != 2 {
			t.Fatalf("fallback = %+v %v calls=%d", result, err, calls)
		}
	})
}

func TestAmbiguousProviderResponseNeverRedispatches(t *testing.T) {
	for _, kind := range []ProviderKind{Anthropic, Mistral, Local} {
		t.Run(string(kind), func(t *testing.T) {
			var posts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/version" {
					http.NotFound(w, r)
					return
				}
				posts.Add(1)
				w.WriteHeader(503)
				_, _ = w.Write([]byte(`{"error":"grammar is too large: max_tokens"}`))
			}))
			defer server.Close()
			config := ProviderConfig{Kind: kind, BaseURL: server.URL, Model: "fixture", APIKey: "fixture-key", Timeout: time.Second}
			var chat chatProvider = newOpenAI(config, "")
			if kind == Anthropic {
				chat = newAnthropic(config)
			} else if kind == Local {
				chat = newLocal(config, "")
			}
			_, err := (&baseProvider{chat: chat, timeout: time.Second}).Complete(t.Context(), CompletionRequest{Schema: json.RawMessage(textUnitSchema)})
			if err == nil || posts.Load() != 1 {
				t.Fatalf("completion requests=%d err=%v", posts.Load(), err)
			}
		})
	}
}

func TestProviderTimeoutRedirectAndBodyBounds(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-time.After(100 * time.Millisecond)
			_ = json.NewEncoder(w).Encode(map[string]string{"ok": "late"})
		}))
		defer server.Close()
		err := newTransport(10*time.Millisecond, false).doJSON(t.Context(), http.MethodGet, server.URL, nil, nil, nil)
		var providerError *ProviderError
		if !errors.As(err, &providerError) || providerError.Kind != ErrTimeout {
			t.Fatalf("timeout = %v", err)
		}
	})
	t.Run("authenticated redirect to another host", func(t *testing.T) {
		var received atomic.Bool
		second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { received.Store(true) }))
		defer second.Close()
		first := httptest.NewServer(http.RedirectHandler(second.URL, http.StatusFound))
		defer first.Close()
		headers := http.Header{"Authorization": []string{"Bearer fixture-token"}}
		err := newTransport(time.Second, true).doJSON(t.Context(), http.MethodGet, first.URL, headers, nil, nil)
		if err == nil || received.Load() {
			t.Fatalf("credential redirect was allowed: %v", err)
		}
	})
	t.Run("bounded response body", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(strings.Repeat("x", 1<<20+128))) }))
		defer server.Close()
		err := newTransport(time.Second, false).doJSON(t.Context(), http.MethodGet, server.URL, nil, nil, nil)
		var target *ProviderError
		if !errors.As(err, &target) || target.Kind != ErrProvider {
			t.Fatalf("body bound = %v", err)
		}
	})
}
