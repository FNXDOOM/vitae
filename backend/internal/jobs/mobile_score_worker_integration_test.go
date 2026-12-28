//go:build integration

package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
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

func mobileScoreWorkerFixture(t *testing.T, fail bool, hook func(*ai.UnitFactory) jobs.ScoreGenerator) (*storetest.Env, store.MobileScoreCommand, *jobs.UnitWorker, *atomic.Int32) {
	e, command := storetest.SeedMobileScore(t)
	factory, err := ai.NewUnitFactory(e.Store, "score-fixture-secret-abcdefghijk", "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	calls := &atomic.Int32{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/version" {
			_ = json.NewEncoder(w).Encode(map[string]string{"other": "local-disambiguation"})
			return
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-score-key" {
			w.WriteHeader(401)
			return
		}
		calls.Add(1)
		body := map[string]any{}
		decoder := json.NewDecoder(r.Body)
		if err := decoder.Decode(&body); err != nil {
			t.Error("provider body unreadable")
		}
		payload, _ := json.Marshal(body)
		for _, private := range []string{"score-private@fixture.invalid", "score-private-phone", "Private Candidate", "Private referee"} {
			if strings.Contains(string(payload), private) {
				t.Errorf("private input in score request: %q", private)
			}
		}
		if fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		answer := map[string]any{
			"requirements": []any{map[string]any{"line": 0, "kind": "other", "covered": false, "evidence": "", "skill": ""}, map[string]any{"line": 1, "kind": "must", "covered": true, "evidence": "Go engineer at Ledgerly", "skill": "Go"}, map[string]any{"line": 2, "kind": "nice", "covered": false, "evidence": "", "skill": "Dutch"}, map[string]any{"line": 3, "kind": "other", "covered": false, "evidence": "", "skill": ""}},
			"work":         map[string]any{"level": 3, "reason": "At Ledgerly you built backend tools."},
			"extra":        map[string]any{"level": 1, "reason": ""}, "education": map[string]any{"level": 2, "reason": "Your education meets it."},
			"seniority": map[string]any{"fit": "fits", "reason": "The role is within your levels."},
			"location":  map[string]any{"fit": "fits", "reason": ""}, "thin": false,
		}
		encoded, err := json.Marshal(answer)
		if err != nil {
			panic(err)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{"content": string(encoded)}, "finish_reason": "stop"}}, "usage": map[string]int{"prompt_tokens": 15, "completion_tokens": 5}})
	}))
	t.Cleanup(server.Close)
	factory.Getenv = func(name string) string {
		switch name {
		case "DOSSIER_AI_PROVIDER":
			return "LOCAL"
		case "DOSSIER_AI_URL":
			return server.URL
		case "DOSSIER_AI_MODEL":
			return "score-fixture"
		case "DOSSIER_AI_KEY":
			return "fixture-score-key"
		default:
			return ""
		}
	}
	worker, err := jobs.NewUnitWorker(e.Store, func(context.Context, store.UnitExecution, jobs.BeforeProvider) (store.UnitAnswer, error) {
		return store.UnitAnswer{}, errors.New("unit is not this score fixture")
	}, 1, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	generator := factory.ScoreMobilePosition
	if hook != nil {
		generator = hook(factory)
	}
	if err := worker.EnableMobileScoring(generator); err != nil {
		t.Fatal(err)
	}
	return e, command, worker, calls
}

func TestRealMobileScoreWorkerOnce(t *testing.T) {
	e, command, worker, calls := mobileScoreWorkerFixture(t, false, nil)
	started, err := e.Store.StartMobilePositionScore(t.Context(), command, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := e.Store.QueuedMobileScoreIDs(t.Context(), 100)
	if err != nil || started.Status != "QUEUED" || len(ids) != 1 {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	for range 2 {
		go func() {
			defer wg.Done()
			if err := worker.ProcessMobileScore(t.Context(), ids[0]); err != nil {
				t.Errorf("process: %v", err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("provider calls = %d", calls.Load())
	}
	state, err := e.Store.PositionScoreStatus(t.Context(), command.TokenID, command.ProfileID, command.PositionID, e.Now)
	if err != nil || state.Score == nil || *state.Score != 88 || state.Status != "DONE" {
		t.Fatalf("state = %+v %v", state, err)
	}
	var reasons, flags, breakdown string
	if err := e.DB.QueryRow(scoreSQLBinder(`SELECT reasons,"redFlags",breakdown FROM "PostingScore" WHERE "profileId"=?`), command.ProfileID).Scan(&reasons, &flags, &breakdown); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reasons, "Ledgerly") || flags != "[]" || !strings.Contains(breakdown, "Ledgerly") {
		t.Errorf("persisted score = %q %q %q", reasons, flags, breakdown)
	}
	if *state.Score != 88 {
		t.Errorf("score = %d", *state.Score)
	}
}

func TestScoreWorkerRefusesConcurrentStartup(t *testing.T) {
	e, command, worker, calls := mobileScoreWorkerFixture(t, false, nil)
	queues := jobs.EnabledQueues{Scores: true}
	if err := worker.Start(t.Context(), queues); err != nil {
		t.Fatal(err)
	}
	defer worker.Stop(context.Background())
	second, err := jobs.NewUnitWorker(e.Store, func(context.Context, store.UnitExecution, jobs.BeforeProvider) (store.UnitAnswer, error) {
		return store.UnitAnswer{}, store.ErrConflict
	}, 1, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.EnableMobileScoring(func(context.Context, store.MobileScoreExecution, jobs.BeforeProvider) (store.ScoreAnswer, error) {
		return store.ScoreAnswer{}, store.ErrConflict
	}); err != nil {
		t.Fatal(err)
	}
	if err := second.Start(t.Context(), queues); err == nil {
		second.Stop(context.Background())
		t.Fatal("second process acquired a live worker queue")
	}
	if err := worker.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := second.Start(t.Context(), queues); err != nil {
		t.Fatal(err)
	}
	if err := second.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.StartMobilePositionScore(t.Context(), command, e.Now); err != nil {
		t.Fatal(err)
	}
	ids, err := e.Store.QueuedMobileScoreIDs(t.Context(), 1)
	if err != nil || len(ids) != 1 {
		t.Fatal(ids, err)
	}
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	if err := worker.ProcessMobileScore(t.Context(), ids[0]); err == nil {
		t.Fatal("revoked score accepted")
	}
	ids, err = e.Store.QueuedMobileScoreIDs(t.Context(), 1)
	if err != nil || len(ids) != 0 || calls.Load() != 0 {
		t.Fatalf("stale score queue=%v calls=%d err=%v", ids, calls.Load(), err)
	}
}

func TestRealMobileScoreFailureIsUnknown(t *testing.T) {
	e, command, worker, calls := mobileScoreWorkerFixture(t, true, nil)
	if _, err := e.Store.StartMobilePositionScore(t.Context(), command, e.Now); err != nil {
		t.Fatal(err)
	}
	ids, _ := e.Store.QueuedMobileScoreIDs(t.Context(), 100)
	if err := worker.ProcessMobileScore(t.Context(), ids[0]); err == nil {
		t.Fatal("transport failure reported as success")
	}
	status, err := e.Store.PositionScoreStatus(t.Context(), command.TokenID, command.ProfileID, command.PositionID, e.Now)
	if err != nil || status.Status != "UNKNOWN" {
		t.Fatalf("state = %+v %v", status, err)
	}
	if calls.Load() != 1 {
		t.Fatalf("failure retried %d times", calls.Load())
	}
	if ids, _ := e.Store.QueuedMobileScoreIDs(t.Context(), 100); len(ids) != 0 {
		t.Fatal("unknown work is queued again")
	}
}

func TestRealMobileScoreRejectsChangedInputBeforeProvider(t *testing.T) {
	var fixtureEnv *storetest.Env
	hook := func(factory *ai.UnitFactory) jobs.ScoreGenerator {
		return func(ctx context.Context, execution store.MobileScoreExecution, before jobs.BeforeProvider) (store.ScoreAnswer, error) {
			fixtureEnv.Exec(`INSERT INTO "ProfileField" (key,value,"updatedAt") VALUES ('city','Changed while queued',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, fixtureEnv.Now)
			return factory.ScoreMobilePosition(ctx, execution, before)
		}
	}
	var command store.MobileScoreCommand
	var worker *jobs.UnitWorker
	fixtureEnv, command, worker, calls := mobileScoreWorkerFixture(t, false, hook)
	if _, err := fixtureEnv.Store.StartMobilePositionScore(t.Context(), command, fixtureEnv.Now); err != nil {
		t.Fatal(err)
	}
	ids, err := fixtureEnv.Store.QueuedMobileScoreIDs(t.Context(), 20)
	if err != nil || len(ids) != 1 {
		t.Fatalf("queue = %v %v", ids, err)
	}
	if err := worker.ProcessMobileScore(t.Context(), ids[0]); err == nil {
		t.Fatal("changed source was reported as completed")
	}
	state, err := fixtureEnv.Store.PositionScoreStatus(t.Context(), command.TokenID, command.ProfileID, command.PositionID, fixtureEnv.Now)
	if err != nil || state.Status != "UNKNOWN" {
		t.Fatalf("state = %+v %v", state, err)
	}
	if calls.Load() != 0 {
		t.Fatalf("stale source reached provider %d times", calls.Load())
	}
}
