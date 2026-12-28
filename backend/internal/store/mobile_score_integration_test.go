//go:build integration

package store_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestMobileScoreConcurrentSubmission(t *testing.T) {
	e, command := storetest.SeedMobileScore(t)
	type outcome struct {
		result store.ScoreResult
		err    error
	}
	results := make(chan outcome, 3)
	for range 3 {
		go func() {
			result, err := e.Store.StartMobilePositionScore(t.Context(), command, e.Now)
			results <- outcome{result, err}
		}()
	}
	newJobs := 0
	for range 3 {
		got := <-results
		if got.err != nil || got.result.Status != "QUEUED" {
			t.Errorf("concurrent submit: %+v %v", got.result, got.err)
		} else if !got.result.Replayed {
			newJobs++
		}
	}
	ids, err := e.Store.QueuedMobileScoreIDs(t.Context(), 3)
	if err != nil || len(ids) != 1 || newJobs != 1 {
		t.Fatalf("new jobs=%d, queued=%v: %v", newJobs, ids, err)
	}
}

func TestMobileScoreMissingRequestBlocksDispatch(t *testing.T) {
	e, c := storetest.SeedMobileScore(t)
	if _, err := e.Store.StartMobilePositionScore(t.Context(), c, e.Now); err != nil {
		t.Fatal(err)
	}
	ids, err := e.Store.QueuedMobileScoreIDs(t.Context(), 1)
	if err != nil || len(ids) != 1 {
		t.Fatal("queued score", err)
	}
	execution, ok, err := e.Store.ClaimMobileScore(t.Context(), ids[0], e.Now)
	if err != nil || !ok {
		t.Fatal("claim", err)
	}
	e.Exec(`DELETE FROM "MobileRequest" WHERE operation LIKE 'position-score:%'`)
	if err := e.Store.ReserveMobileScore(t.Context(), &execution); !errors.Is(err, store.ErrNotFound) || execution.ProviderStarted {
		t.Fatal("missing command authorized provider", err)
	}
}

func TestMobileScoreCommandLifecyclePreservesOwnership(t *testing.T) {
	e, command := storetest.SeedMobileScore(t)
	started, err := e.Store.StartMobilePositionScore(t.Context(), command, e.Now)
	if err != nil || started.Status != "QUEUED" || started.Replayed {
		t.Fatalf("start = %+v %v", started, err)
	}
	replayed, err := e.Store.StartMobilePositionScore(t.Context(), command, e.Now)
	if err != nil || !replayed.Replayed || replayed.Status != "QUEUED" {
		t.Fatalf("replay = %+v %v", replayed, err)
	}
	changed := command
	changed.Revision = "2020-01-01T00:00:00Z"
	if _, err := e.Store.StartMobilePositionScore(t.Context(), changed, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("changed command = %v", err)
	}
	slot, err := domain.PositionScoreSlot(command.ProfileID, command.PositionID)
	if err != nil {
		t.Fatal(err)
	}
	var jobID string
	if err := e.DB.QueryRow(scoreBinder(`SELECT "resourceId" FROM "MobileRequest" WHERE "key"=?`), slot).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimMobileScore(t.Context(), jobID, e.Now)
	if err != nil || !claimed || execution.JobID != jobID {
		t.Fatalf("claim = %+v %v %v", execution, claimed, err)
	}
	if _, claimed, err = e.Store.ClaimMobileScore(t.Context(), jobID, e.Now); err != nil || claimed {
		t.Fatalf("duplicate claim = %v %v", claimed, err)
	}
	stale := execution
	if err := e.Store.ReserveMobileScore(t.Context(), &execution); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.ReserveMobileScore(t.Context(), &stale); err == nil {
		t.Fatal("duplicate provider reservation")
	}
	if !execution.ProviderStarted {
		t.Fatal("provider reservation did not remember its boundary")
	}
	answer := store.ScoreAnswer{ScoredWith: "score-posting@3", Fit: store.ScoreFit{Score: 83, Reasons: []string{"Work 25/25: Direct experience."}, RedFlags: []string{}, Breakdown: store.ScoreBreakdown{Factors: []store.FactorLine{{Factor: "work", Points: 25, Max: 25, Reason: "Direct experience."}}, Requirements: []store.RequirementAnswer{}}}}
	if err := e.Store.CompleteMobileScore(t.Context(), execution, answer, e.Now); err != nil {
		t.Fatal(err)
	}
	status, err := e.Store.PositionScoreStatus(t.Context(), command.TokenID, command.ProfileID, command.PositionID, e.Now)
	if err != nil || status.Status != "DONE" || status.Score == nil || *status.Score != 83 {
		t.Fatalf("terminal = %+v %v", status, err)
	}
	var reason, method string
	if err := e.DB.QueryRow(scoreBinder(`SELECT reasons,"scoredWith" FROM "PostingScore" WHERE "profileId"=?`), command.ProfileID).Scan(&reason, &method); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reason, "Direct experience.") || method != "score-posting@3" {
		t.Fatalf("saved score metadata: %q %q", reason, method)
	}
	// A stale first score is replaced only after the source checks succeed.
	second := command
	e.Exec(`INSERT INTO "PersonalToken" (id,name,hash,"passwordFingerprint","readOnly","createdAt") VALUES ('new-pairing','Replacement','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','fixture',false,?)`, e.Now)
	second.TokenID = "new-pairing"
	second.RequestKey = "mobile-score-second-key"
	if _, err := e.Store.StartMobilePositionScore(t.Context(), second, e.Now); err != nil {
		t.Fatal(err)
	}
	jobIDs, err := e.Store.QueuedMobileScoreIDs(t.Context(), 100)
	if err != nil || len(jobIDs) != 1 {
		t.Fatalf("next queue = %v %v", jobIDs, err)
	}
	execution, claimed, err = e.Store.ClaimMobileScore(t.Context(), jobIDs[0], e.Now)
	if err != nil || !claimed {
		t.Fatalf("next claim = %v %v", claimed, err)
	}
	if err := e.Store.ReserveMobileScore(t.Context(), &execution); err != nil {
		t.Fatal(err)
	}
	answer.Fit.Score = 87
	if err := e.Store.CompleteMobileScore(t.Context(), execution, answer, e.Now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.PositionScoreStatus(t.Context(), command.TokenID, command.ProfileID, command.PositionID, e.Now); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("previous pairing can see replacement score", err)
	}
	status, err = e.Store.PositionScoreStatus(t.Context(), second.TokenID, command.ProfileID, command.PositionID, e.Now)
	if err != nil || status.Score == nil || *status.Score != 87 {
		t.Fatalf("replaced score = %+v %v", status, err)
	}
}

func TestMobileScoreSourceFencesAndNoLegacyAdoption(t *testing.T) {
	e, command := storetest.SeedMobileScore(t)
	if _, err := e.Store.StartMobilePositionScore(t.Context(), command, e.Now); err != nil {
		t.Fatal(err)
	}
	var jobID string
	if err := e.DB.QueryRow(scoreBinder(`SELECT j.id FROM "GoJobExecution" g JOIN "Job" j ON j.id=g."jobId" WHERE j.type='mobile-position-score' LIMIT 1`)).Scan(&jobID); err != nil {
		t.Fatal(err)
	}
	execution, _, err := e.Store.ClaimMobileScore(t.Context(), jobID, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Store.ReserveMobileScore(t.Context(), &execution); err != nil {
		t.Fatal(err)
	}
	e.Exec(`UPDATE "ProfileField" SET value='Changed after reservation' WHERE key='city'`)
	answer := store.ScoreAnswer{ScoredWith: "score-posting@3", Fit: store.ScoreFit{Score: 90}}
	if err := e.Store.CompleteMobileScore(t.Context(), execution, answer, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale profile accepted: %v", err)
	}
	stopped, err := e.Store.StopMobileScore(t.Context(), jobID, e.Now)
	if err != nil || !stopped {
		t.Fatalf("stop = %v %v", stopped, err)
	}
	status, err := e.Store.PositionScoreStatus(t.Context(), command.TokenID, command.ProfileID, command.PositionID, e.Now)
	if err != nil || status.Status != "UNKNOWN" {
		t.Fatalf("stale result claimed done: %+v %v", status, err)
	}
	if ids, _ := e.Store.QueuedMobileScoreIDs(t.Context(), 20); len(ids) != 0 {
		t.Fatal("terminal score retried through queue")
	}
	legacyID := "legacy-position-only"
	jobJSON, _ := json.Marshal(store.MobileScoreInput{PositionID: command.PositionID, ProfileID: command.ProfileID, TokenID: command.TokenID, Revision: command.Revision, Snapshot: "notscoring", Scorer: "AI"})
	e.Exec(`INSERT INTO "Job" (id,type,key,status,input,"updatedAt") VALUES (?,?,'legacy-slot','QUEUED',?,?)`, legacyID, store.LegacyScoreJobType, string(jobJSON), e.Now)
	if _, claimed, err := e.Store.ClaimMobileScore(t.Context(), legacyID, e.Now); err != nil || claimed {
		t.Fatalf("unowned legacy job adopted: %v %v", claimed, err)
	}
}

func TestMobileScoreRecoveryPreservesAmbiguity(t *testing.T) {
	e, command := storetest.SeedMobileScore(t)
	e.Exec(`INSERT INTO "Job" (id,type,status,input,"updatedAt") VALUES ('legacy-run','mobile-position-score','RUNNING','{}',?)`, e.Now)
	if err := e.Store.RecoverMobileScores(t.Context(), e.Now); err != nil {
		t.Fatal(err)
	}
	var legacyStatus string
	if err := e.DB.QueryRow(`SELECT status FROM "Job" WHERE id='legacy-run'`).Scan(&legacyStatus); err != nil || legacyStatus != "RUNNING" {
		t.Fatalf("pre-existing legacy job was reclaimed: %q %v", legacyStatus, err)
	}
	if _, err := e.Store.StartMobilePositionScore(t.Context(), command, e.Now); err != nil {
		t.Fatal(err)
	}
	ids, err := e.Store.QueuedMobileScoreIDs(t.Context(), 100)
	if err != nil || len(ids) != 1 {
		t.Fatal(err)
	}
	if _, _, err := e.Store.ClaimMobileScore(t.Context(), ids[0], e.Now); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond)
	if err := e.Store.RecoverMobileScores(t.Context(), e.Now); err != nil {
		t.Fatal(err)
	}
	state, err := e.Store.PositionScoreStatus(t.Context(), command.TokenID, command.ProfileID, command.PositionID, e.Now)
	if err != nil || state.Status != "UNKNOWN" {
		t.Fatalf("recovery = %+v %v", state, err)
	}
}
