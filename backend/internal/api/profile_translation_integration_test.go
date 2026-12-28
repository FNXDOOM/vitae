//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestStandaloneProfileTranslationSurvivesClientDisconnect(t *testing.T) {
	e := standaloneAPI(t)
	command := storetest.SeedProfileTranslation(t, e.database)
	providerBegun := make(chan struct{}, 1)
	releaseProvider := make(chan struct{})
	var completions int
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			select {
			case providerBegun <- struct{}{}:
			default:
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"other": "scoped-local"})
			return
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer translation-http-fixture" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body.Messages) != 2 {
			t.Fatalf("message count = %d", len(body.Messages))
		}
		var translated store.TranslatableProfile
		prefix := "Translate this into " + command.Language + ":\n"
		if !strings.HasPrefix(body.Messages[1].Content, prefix) || json.Unmarshal([]byte(strings.TrimPrefix(body.Messages[1].Content, prefix)), &translated) != nil {
			t.Fatal("structured scoped payload missing")
		}
		serialized := fmt.Sprintf("%+v", body)
		if strings.Contains(serialized, "private@fixture.invalid") || strings.Contains(serialized, "private-phone") {
			t.Fatal("contact data reached provider")
		}
		translated.Headline = "Diseñador de producto"
		translated.Summary = "Herramientas backend tranquilas."
		translated.Skills[0].Group = "Métodos"
		translated.Experience[0].Role = "Diseñador"
		translated.Experience[0].Bullets = "Dirigí la investigación\nEntregué tokens"
		select {
		case <-releaseProvider:
		case <-t.Context().Done():
			return
		}
		completions++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": profileTranslationFixtureJSON(translated)}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 3, "completion_tokens": 2}})
	}))
	defer provider.Close()
	factory, err := ai.NewUnitFactory(e.database.Store, testSecret, "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	factory.Getenv = func(key string) string {
		switch key {
		case "DOSSIER_AI_PROVIDER":
			return "LOCAL"
		case "DOSSIER_AI_URL":
			return provider.URL
		case "DOSSIER_AI_MODEL":
			return "translation-http-fixture"
		case "DOSSIER_AI_KEY":
			return "translation-http-fixture"
		case "DOSSIER_AI_TIMEOUT_SECONDS":
			return "5"
		default:
			return ""
		}
	}
	worker, err := jobs.NewUnitWorker(e.database.Store, factory.Generate, 1, 2*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.EnableProfileTranslation(factory.TranslateProfile); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := worker.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	e.server.config.ProfileManagement = true
	e.server.config.GoRegenerationEnabled = true
	e.server.config.IndependentProfileTranslation = true
	if err := WithUnitWorker(t.Context(), worker)(e.server); err != nil {
		t.Fatal(err)
	}
	token := e.issueWorkerToken(t)
	if response := e.request(t, http.MethodGet, "/api/mobile/v1/session", nil, bearer(token)); response.Code != 200 || !decodeBody[sessionResponse](t, response).Capabilities["profiles.manage.translate"] {
		t.Fatal("profile translation capability missing")
	}
	revision := decodeBody[profileManagementView](t, e.request(t, http.MethodGet, "/api/mobile/v1/profiles/manage?profileId=profile-1", nil, bearer(token)))
	commandJSON, _ := json.Marshal(map[string]string{"action": "TRANSLATE", "revision": revision.Revision, "name": command.Name, "language": command.Language})
	transport := httptest.NewTLSServer(e.server)
	defer transport.Close()
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, transport.URL+"/api/mobile/v1/profiles/manage?profileId="+command.SourceID, bytes.NewReader(commandJSON))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", command.Key)
	request.Header.Set("Content-Type", "application/json")
	response, err := transport.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var accepted store.TranslationReceipt
	payload, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil || response.StatusCode != http.StatusAccepted || json.Unmarshal(payload, &accepted) != nil {
		t.Fatalf("accepted = %d %s %v", response.StatusCode, payload, err)
	}
	select {
	case <-providerBegun:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not begin")
	}
	cancel()
	for i := 0; i < 100; i++ {
		var phase string
		if err := e.database.DB.QueryRow(testSQLParam(`SELECT phase FROM "GoProfileTranslation" WHERE id=?`), accepted.ProfileID).Scan(&phase); err != nil {
			t.Fatal(err)
		}
		if phase == "PROVIDER_STARTED" {
			break
		}
		if i == 99 {
			t.Fatal("translation did not reserve provider work")
		}
		time.Sleep(10 * time.Millisecond)
	}
	close(releaseProvider)
	statusURL := "/api/mobile/v1/profiles/profile-1/translations/" + accepted.ProfileID
	for i := 0; i < 200; i++ {
		response := e.request(t, http.MethodGet, statusURL, nil, bearer(token))
		if response.Code == http.StatusOK && decodeBody[store.TranslationStatus](t, response).Status == "DONE" {
			break
		}
		if i == 199 {
			t.Fatalf("translation status failed: %d", response.Code)
		}
		time.Sleep(10 * time.Millisecond)
	}
	var headline string
	if err := e.database.DB.QueryRow(testSQLParam(`SELECT headline FROM "Profile" WHERE id=?`), accepted.ProfileID).Scan(&headline); err != nil || headline != "Diseñador de producto" {
		t.Fatalf("headline = %q %v", headline, err)
	}
	otherToken := e.issueToken(t, false)
	if denied := e.request(t, http.MethodGet, statusURL, nil, bearer(otherToken)); denied.Code != 404 {
		t.Fatalf("cross-token status = %d", denied.Code)
	}
	replay := e.request(t, http.MethodPost, "/api/mobile/v1/profiles/manage?profileId="+command.SourceID, string(commandJSON), map[string]string{"Authorization": "Bearer " + token, "Idempotency-Key": command.Key})
	if replay.Code != 200 || replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay = %d %s", replay.Code, replay.Body)
	}
	receipt := decodeBody[store.TranslationReceipt](t, replay)
	if receipt.ProfileID != accepted.ProfileID || receipt.Status != "DONE" {
		t.Fatalf("replay changed operation identity or outcome: %+v", receipt)
	}
	if completions != 1 {
		t.Fatalf("duplicate provider completion calls = %d", completions)
	}
}
