//go:build integration

package api

import (
	"bytes"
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
	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestStandaloneMobileScoreSurvivesClientDisconnect(t *testing.T) {
	e := newTestAPI(t)
	command := storetest.SeedMobileScoreInto(t, e.database)
	begun := make(chan struct{}, 1)
	release := make(chan struct{})
	var completions atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			_ = json.NewEncoder(w).Encode(map[string]string{"other": "local-disambiguation"})
			return
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-score-key" {
			w.WriteHeader(401)
			return
		}
		completions.Add(1)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if !strings.Contains(string(body), "posting_factors") {
			t.Error("missing score schema")
			w.WriteHeader(400)
			return
		}
		for _, secret := range []string{"score-private@fixture.invalid", "score-private-phone", "Private Candidate", "Private referee"} {
			if strings.Contains(string(body), secret) {
				t.Error("private profile input reached model")
			}
		}
		begun <- struct{}{}
		select {
		case <-release:
		case <-t.Context().Done():
			return
		}
		const factors = `{"requirements":[{"line":0,"kind":"other","covered":false,"evidence":"","skill":""},{"line":1,"kind":"must","covered":true,"evidence":"Go engineer at Ledgerly","skill":"Go"},{"line":2,"kind":"nice","covered":false,"evidence":"","skill":"Dutch"},{"line":3,"kind":"other","covered":false,"evidence":"","skill":""}],"work":{"level":3,"reason":"You built backend tools at Ledgerly."},"extra":{"level":1,"reason":""},"education":{"level":2,"reason":"Your education fits."},"seniority":{"fit":"fits","reason":"Your levels match."},"location":{"fit":"fits","reason":""},"thin":false}`
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"content":`)
		bytesJSON, _ := json.Marshal(factors)
		w.Write(bytesJSON)
		io.WriteString(w, `},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`)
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
			return "score-fixture"
		case "DOSSIER_AI_KEY":
			return "fixture-score-key"
		case "DOSSIER_AI_TIMEOUT_SECONDS":
			return "5"
		default:
			return ""
		}
	}
	worker, err := jobs.NewUnitWorker(e.database.Store, factory.Generate, 1, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.EnableMobileScoring(factory.ScoreMobilePosition); err != nil {
		t.Fatal(err)
	}
	e.server.config.Standalone = true
	e.server.config.NextInternalURL = ""
	e.server.config.Positions = true
	e.server.config.PositionScore = true
	e.server.config.PositionStatus = true
	e.server.config.GoRegenerationEnabled = true
	e.server.config.GoScoreWorker = true
	if err := WithUnitWorker(t.Context(), worker)(e.server); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := worker.Stop(ctx); err != nil {
			t.Error(err)
		}
	})
	token := e.issueToken(t, false)
	identity, err := e.database.Store.VerifyPersonalToken(t.Context(), auth.HashToken(token), e.auth.Fingerprint(), e.database.Now)
	if err != nil {
		t.Fatal(err)
	}
	command.TokenID = identity.ID
	// This disposable token must be valid under the fixture's API clock and the
	// real clock used by its provider worker; expiry is not under test here.
	e.database.Exec(`UPDATE "PersonalToken" SET "expiresAt"=NULL WHERE id=?`, identity.ID)
	body, _ := json.Marshal(map[string]string{"revision": command.Revision})
	transport := httptest.NewTLSServer(e.server)
	defer transport.Close()
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, transport.URL+"/api/mobile/v1/positions/"+command.PositionID+"/score?profileId="+command.ProfileID, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Idempotency-Key", command.RequestKey)
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err := transport.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	acceptedRaw, readErr := io.ReadAll(response.Body)
	response.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("score request = %d %s", response.StatusCode, acceptedRaw)
	}
	select {
	case <-begun:
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not start")
	}
	cancel()
	close(release)
	statusURL := "/api/mobile/v1/positions/" + command.PositionID + "/score?profileId=" + command.ProfileID
	for i := 0; i < 200; i++ {
		reply := e.request(t, http.MethodGet, statusURL, nil, bearer(token))
		if reply.Code == 200 && decodeBody[domain.ScoreStatus](t, reply).Status == "DONE" {
			break
		}
		if i == 199 {
			t.Fatalf("score did not finish: %s", reply.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	var saved int
	if err := e.database.DB.QueryRow(testSQLParam(`SELECT score FROM "PostingScore" WHERE "profileId"=?`), command.ProfileID).Scan(&saved); err != nil || saved != 88 {
		t.Fatalf("saved score = %d %v", saved, err)
	}
	reply := e.request(t, http.MethodPost, statusURL, string(body), map[string]string{"Authorization": "Bearer " + token, "Idempotency-Key": command.RequestKey})
	if reply.Code != 200 || reply.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay = %d %s", reply.Code, reply.Body)
	}
	result := decodeBody[store.ScoreResult](t, reply)
	if result.Status != "DONE" || result.Score == nil || *result.Score != 88 {
		t.Fatalf("replay result = %+v", result)
	}
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id=?`, identity.ID)
	headers := bearer(token)
	headers["Idempotency-Key"] = "readonly-score-request"
	if res := e.request(t, "POST", statusURL, string(body), headers); res.Code != 403 {
		t.Fatalf("enabled score POST for read-only pairing: %d", res.Code)
	}
	if completions.Load() != 1 {
		t.Fatalf("duplicate provider calls = %d", completions.Load())
	}
}
