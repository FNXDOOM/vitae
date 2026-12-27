//go:build integration

package jobs_test

import (
	"sync"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestTwoWorkersClaimDocumentOnlyOnce(t *testing.T) {
	e, _, worker, calls, _ := documentWorkerFixture(t)
	started, err := startAndProcessDocument(t, e, "app-empty", domain.DocumentKindResume, "generate", "")
	if err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	var first, second error
	group.Add(2)
	go func() { defer group.Done(); first = worker.ProcessDocument(t.Context(), started.JobID) }()
	go func() { defer group.Done(); second = worker.ProcessDocument(t.Context(), started.JobID) }()
	group.Wait()
	if first != nil || second != nil {
		t.Fatalf("unexpected worker failures: %v / %v", first, second)
	}
	if calls.Load() != 1 {
		t.Fatalf("one durable document job reached provider %d times", calls.Load())
	}
	scope := domain.DocumentJobScope{JobID: started.JobID, ApplicationID: "app-empty", ProfileID: "profile-1", TokenID: "document-token", Kind: domain.DocumentKindResume}
	status, err := e.Store.DocumentAIStatus(t.Context(), scope, e.Now)
	if err != nil || status != "DONE" {
		t.Fatalf("status = %q %v", status, err)
	}
	var history int
	e.DB.QueryRow(`SELECT COUNT(*) FROM "Document" WHERE "applicationId"='app-empty'`).Scan(&history)
	if history != 1 {
		t.Fatalf("concurrent process wrote %d documents", history)
	}
}
