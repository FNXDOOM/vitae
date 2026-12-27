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
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

type translationProviderOptions struct {
	failTransport, invalidSchema bool
}

func translationWorkerFixture(t *testing.T, options *translationProviderOptions) (*storetest.Env, store.TranslationCommand, *jobs.UnitWorker, *ai.UnitFactory, *atomic.Int32) {
	e, command := storetest.SeedTranslationCommand(t)
	factory, err := ai.NewUnitFactory(e.Store, "abcdefghijklmnopqrstuvwxyz0123456789abcdef", "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/version" {
			_ = json.NewEncoder(w).Encode(map[string]string{"other": "local-disambiguation"})
			return
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer translation-fixture-key" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		calls.Add(1)
		var body struct{ Messages []map[string]string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body.Messages) < 2 || body.Messages[0]["role"] != "system" || body.Messages[len(body.Messages)-1]["role"] != "user" {
			t.Error("translation messages did not preserve the task protocol")
		}
		text := fmt.Sprintf("%v", body.Messages)
		if strings.Contains(text, "private@fixture.invalid") || strings.Contains(text, "private-phone") || strings.Contains(text, "Northwind") {
			t.Error("private company/contact data reached translation")
		}
		if options != nil && options.failTransport {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if options != nil && options.invalidSchema {
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": `{"profile":{}}`}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 9, "completion_tokens": 8}})
			return
		}
		const prefix = "Translate this into Spanish:\n"
		var original store.TranslatableProfile
		if err := json.Unmarshal([]byte(strings.TrimPrefix(body.Messages[1]["content"], prefix)), &original); err != nil {
			t.Errorf("scoped profile payload invalid: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		original.Headline = "Diseñador de producto"
		original.Summary = "Herramientas backend tranquilas."
		original.Skills[0].Group = "Métodos"
		original.Experience[0].Role = "Diseñador"
		original.Experience[0].Bullets = "Dirigí la investigación\nEntregué tokens"
		original.CustomSections[0].Title = "Premios"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": jsonString(original)}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 9, "completion_tokens": 8}})
	}))
	t.Cleanup(provider.Close)
	factory.Getenv = func(key string) string {
		switch key {
		case "DOSSIER_AI_PROVIDER":
			return "LOCAL"
		case "DOSSIER_AI_URL":
			return provider.URL
		case "DOSSIER_AI_MODEL":
			return "translation-fixture"
		case "DOSSIER_AI_KEY":
			return "translation-fixture-key"
		case "DOSSIER_AI_TIMEOUT_SECONDS":
			return "5"
		default:
			return ""
		}
	}
	return e, command, newUnitWorkerForTranslation(t, e, factory, nil), factory, &calls
}

func newUnitWorkerForTranslation(t *testing.T, e *storetest.Env, factory *ai.UnitFactory, wrapper jobs.ProfileTranslator) *jobs.UnitWorker {
	worker, err := jobs.NewUnitWorker(e.Store, func(context.Context, store.UnitExecution, jobs.BeforeProvider) (store.UnitAnswer, error) {
		return store.UnitAnswer{}, errors.New("unit tasks are not under test")
	}, 1, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	translator := wrapper
	if translator == nil {
		translator = factory.TranslateProfile
	}
	if err := worker.EnableProfileTranslation(translator); err != nil {
		t.Fatal(err)
	}
	return worker
}

func TestProfileTranslationRealWorkerIsSingleAndComplete(t *testing.T) {
	e, command, worker, _, calls := translationWorkerFixture(t, nil)
	started, err := e.Store.BeginProfileTranslation(t.Context(), command, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	for range 2 {
		go func() {
			defer wg.Done()
			if err := worker.ProcessProfileTranslation(t.Context(), started.ProfileID); err != nil {
				t.Errorf("worker: %v", err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("provider calls = %d", calls.Load())
	}
	status, err := e.Store.ProfileTranslationStatus(t.Context(), command.TokenID, command.SourceID, started.ProfileID, e.Now)
	if err != nil || status.Status != "DONE" {
		t.Fatalf("status = %+v %v", status, err)
	}
	var headline string
	if err := e.DB.QueryRow(translationSQLParam(`SELECT headline FROM "Profile" WHERE id=?`), started.ProfileID).Scan(&headline); err != nil || headline != "Diseñador de producto" {
		t.Fatalf("headline = %q %v", headline, err)
	}
}

func TestProfileTranslationTransportFailureStaysUnknown(t *testing.T) {
	e, command, worker, _, calls := translationWorkerFixture(t, &translationProviderOptions{failTransport: true})
	started, err := e.Store.BeginProfileTranslation(t.Context(), command, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.ProcessProfileTranslation(t.Context(), started.ProfileID); err == nil {
		t.Fatal("provider failure was reported as success")
	}
	status, err := e.Store.ProfileTranslationStatus(t.Context(), command.TokenID, command.SourceID, started.ProfileID, e.Now)
	if err != nil || status.Status != "UNKNOWN" {
		t.Fatalf("status = %+v %v", status, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("ambiguous work was retried %d times", calls.Load())
	}
	if details, err := e.Store.ProfileManagement(t.Context(), started.ProfileID); err != nil || details.Name != command.Name {
		t.Fatalf("unknown clone disappeared: %+v %v", details, err)
	}
	var headline string
	if err := e.DB.QueryRow(translationSQLParam(`SELECT headline FROM "Profile" WHERE id=?`), started.ProfileID).Scan(&headline); err != nil || headline != "Product designer" {
		t.Fatalf("unknown result wrote profile content: %q %v", headline, err)
	}
}

func TestProfileTranslationChangeBeforeProviderDoesNotCall(t *testing.T) {
	e, command, worker, factory, calls := translationWorkerFixture(t, nil)
	if err := worker.EnableProfileTranslation(func(ctx context.Context, execution store.TranslationExecution, before jobs.BeforeProvider) (store.TranslatableProfile, error) {
		e.Exec(`INSERT INTO "ProfileField" (key,value,"updatedAt") VALUES ('city','Changed source',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, e.Now)
		return factory.TranslateProfile(ctx, execution, before)
	}); err != nil {
		t.Fatal(err)
	}
	started, err := e.Store.BeginProfileTranslation(t.Context(), command, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.ProcessProfileTranslation(t.Context(), started.ProfileID); err == nil {
		t.Fatal("source change reached provider")
	}
	status, err := e.Store.ProfileTranslationStatus(t.Context(), command.TokenID, command.SourceID, started.ProfileID, e.Now)
	if err != nil || status.Status != "FAILED" {
		t.Fatalf("status = %+v %v", status, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("provider called %d times before source accepted", calls.Load())
	}
}

func TestProfileTranslationInvalidOutputPreservesClone(t *testing.T) {
	e, command, worker, _, calls := translationWorkerFixture(t, &translationProviderOptions{invalidSchema: true})
	started, err := e.Store.BeginProfileTranslation(t.Context(), command, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.ProcessProfileTranslation(t.Context(), started.ProfileID); err == nil {
		t.Fatal("malformed model output was accepted")
	}
	status, err := e.Store.ProfileTranslationStatus(t.Context(), command.TokenID, command.SourceID, started.ProfileID, e.Now)
	if err != nil || status.Status != "UNKNOWN" {
		t.Fatalf("malformed output status = %+v %v", status, err)
	}
	if calls.Load() < 1 || calls.Load() > 2 {
		t.Fatalf("schema correction was not bounded: %d calls", calls.Load())
	}
	var headline string
	if err := e.DB.QueryRow(translationSQLParam(`SELECT headline FROM "Profile" WHERE id=?`), started.ProfileID).Scan(&headline); err != nil || headline != "Product designer" {
		t.Fatalf("failed output overwrote its clone: %q %v", headline, err)
	}
	before := calls.Load()
	if err := worker.ProcessProfileTranslation(t.Context(), started.ProfileID); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != before {
		t.Fatal("a terminal malformed-output task automatically retried")
	}
}
