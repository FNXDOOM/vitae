//go:build integration

package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func TestDocumentReservationRequiresOriginalAttemptScope(t *testing.T) {
	e, request, _ := documentFixture(t, "app-empty")
	started, err := e.Store.StartDocumentJob(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimDocument(t.Context(), started.JobID, e.Now)
	if err != nil || !claimed {
		t.Fatal("claim", err)
	}
	profile, err := e.Store.DocumentProfileSnapshot(t.Context(), execution)
	if err != nil {
		t.Fatal(err)
	}
	execution.SourceFingerprint = profile.Fingerprint
	e.Exec(`UPDATE "MobileRegenerationAttempt" SET "applicationId"='app-other' WHERE "jobId"=?`, started.JobID)
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("changed document scope dispatched: %v", err)
	}
	e.Exec(`UPDATE "MobileRegenerationAttempt" SET "applicationId"='app-empty' WHERE "jobId"=?`, started.JobID)
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now); err != nil {
		t.Fatal("original scope could not reserve", err)
	}
}

func TestDocumentClaimIsSingleAndProviderStopIsUnknown(t *testing.T) {
	e, request, _ := documentFixture(t, "app-empty")
	started, err := e.Store.StartDocumentJob(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimDocument(t.Context(), started.JobID, e.Now.Add(time.Second))
	if err != nil || !claimed || execution.Operation != store.DocumentGenerate {
		t.Fatalf("claim = %+v, %v, %v", execution, claimed, err)
	}
	_, second, err := e.Store.ClaimDocument(t.Context(), started.JobID, e.Now.Add(time.Second))
	if err != nil || second {
		t.Fatalf("second claim = %v, %v", second, err)
	}
	ids, err := e.Store.QueuedDocumentIDs(t.Context(), 10)
	if err != nil || len(ids) != 0 {
		t.Fatalf("claimed document stayed queued: %v %v", ids, err)
	}
	fingerprint, err := e.Store.DocumentProfileSnapshot(t.Context(), execution)
	if err != nil {
		t.Fatal(err)
	}
	execution.SourceFingerprint = fingerprint.Fingerprint
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now.Add(2*time.Second)); err == nil {
		t.Fatal("provider reserved twice")
	}
	execution.ProviderStarted = true
	stopped, err := e.Store.StopGoJob(t.Context(), started.JobID, "RUNNING", e.Now.Add(3*time.Second))
	if err != nil || !stopped {
		t.Fatalf("stop = %v, %v", stopped, err)
	}
	statusScope := request.Scope
	statusScope.JobID = started.JobID
	status, err := e.Store.DocumentAIStatus(t.Context(), statusScope, e.Now.Add(3*time.Second))
	if err != nil || status != "UNKNOWN" {
		t.Fatalf("unknown status = %q %v", status, err)
	}
	stopped, err = e.Store.StopUnit(t.Context(), started.JobID, "FAILED", time.Now())
	if stopped || err != nil {
		t.Fatalf("document reached unit stop: %v %v", stopped, err)
	}
}

func TestDocumentPreProviderFailureIsDistinct(t *testing.T) {
	e, request, _ := documentFixture(t, "app-empty")
	started, err := e.Store.StartDocumentJob(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	if _, claimed, err := e.Store.ClaimDocument(t.Context(), started.JobID, e.Now.Add(time.Second)); err != nil || !claimed {
		t.Fatalf("claim = %v %v", claimed, err)
	}
	stopped, err := e.Store.StopGoJob(t.Context(), started.JobID, "RUNNING", e.Now.Add(time.Second))
	if err != nil || !stopped {
		t.Fatalf("stop = %v %v", stopped, err)
	}
	scope := request.Scope
	scope.JobID = started.JobID
	status, err := e.Store.DocumentAIStatus(t.Context(), scope, e.Now.Add(time.Second))
	if err != nil || status != "FAILED" {
		t.Fatalf("pre-provider status = %q %v", status, err)
	}
}
