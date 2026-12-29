//go:build integration

package jobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func enqueueRewrite(t *testing.T, e *storetest.Env, unit string) string {
	t.Helper()
	doc, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	job, err := e.Store.StartUnitRegeneration(t.Context(), store.UnitStartRequest{
		Scope:            domain.UnitRegenerationScope{ApplicationID: "app-sent", ProfileID: "profile-1", TokenID: "document-token", Kind: domain.DocumentKindResume, UnitID: unit},
		ExpectedRevision: doc.UpdatedAt.UTC().Format(time.RFC3339Nano), IdempotencyKey: "queue-test-123456-" + unit, Now: e.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return job.JobID
}

func TestWorkerSkipsDisabledWebAndRetiresRevokedDocument(t *testing.T) {
	e, factory, native, calls, _ := documentWorkerFixture(t)
	ctx := t.Context()
	web := e.Store.WithWebDocumentAI("web-fixture")
	const owner = "web_0123456789abcdef0123456789abcdef"
	now := time.Now().UTC()
	if err := web.StartWebSession(ctx, owner, now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	app, err := web.GetApplication(ctx, "app-empty", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	cmd := store.DocumentStartRequest{
		Scope:     domain.DocumentJobScope{ApplicationID: "app-empty", ProfileID: "profile-1", TokenID: owner, Kind: domain.DocumentKindResume},
		Operation: "generate", IdempotencyKey: "web-queued-12345678", ExpectedRevision: app.UpdatedAt.UTC().Format(time.RFC3339Nano), Now: now,
	}
	first, err := web.StartDocumentJob(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	e.Exec(`UPDATE "Job" SET "createdAt"=? WHERE id=?`, e.Now.Add(-time.Hour), first.JobID)
	later, _ := startAndProcessDocument(t, e, "app-invalid", domain.DocumentKindCoverLetter, "generate", "")
	if ids, err := e.Store.QueuedDocumentIDs(ctx, 1); err != nil || len(ids) != 1 || ids[0] != later.JobID {
		t.Error("disabled browser job blocks native queue", ids, err)
	}
	if err := native.ProcessDocument(ctx, first.JobID); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("disabled claim", err)
	}
	if ids, err := web.QueuedDocumentIDs(ctx, 1); err != nil || len(ids) != 1 || ids[0] != first.JobID {
		t.Fatal("disabled worker changed queued job", ids, err)
	}
	if err := web.EndWebSession(ctx, owner); err != nil {
		t.Fatal(err)
	}
	worker, err := jobs.NewUnitWorker(web, factory.Generate, 1, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.EnableDocumentGeneration(factory.GenerateDocument); err != nil {
		t.Fatal(err)
	}
	if err := worker.ProcessDocument(ctx, first.JobID); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("revoked claim", err)
	}
	if ids, err := web.QueuedDocumentIDs(ctx, 1); err != nil || len(ids) != 1 || ids[0] != later.JobID || calls.Load() != 0 {
		t.Fatal("revoked job blocked queue or dispatched", ids, err, calls.Load())
	}
	var retired bool
	if err := e.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "MobileRegenerationAttempt" WHERE "applicationId"='app-empty' AND phase='FAILED_PRE_PROVIDER' AND "providerStarted"=false)`).Scan(&retired); err != nil || !retired {
		t.Fatal("revoked job outcome", err)
	}
}

func TestWorkerAdvancesPastInvalidDocumentWithUnitsDisabled(t *testing.T) {
	e, _, worker, calls, _ := documentWorkerFixture(t)
	first, _ := startAndProcessDocument(t, e, "app-invalid", domain.DocumentKindCoverLetter, "generate", "")
	e.Exec(`UPDATE "Job" SET input='{}',"createdAt"=? WHERE id=?`, e.Now.Add(-24*time.Hour), first.JobID)
	next, _ := startAndProcessDocument(t, e, "app-empty", domain.DocumentKindResume, "generate", "")
	unit := enqueueRewrite(t, e, "summary")
	e.Exec(`UPDATE "Job" SET input='{}' WHERE id=?`, unit)
	ids, err := e.Store.QueuedDocumentIDs(t.Context(), 2)
	if err != nil || len(ids) != 2 || ids[0] != first.JobID || ids[1] != next.JobID {
		t.Fatal("unexpected queue", ids, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := worker.ProcessDocument(ctx, first.JobID); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled claim", err)
	}
	if err := worker.Start(t.Context(), jobs.EnabledQueues{Documents: true}); err != nil {
		t.Fatal(err)
	}
	defer worker.Stop(context.Background())
	scope := domain.DocumentJobScope{ApplicationID: "app-empty", ProfileID: "profile-1", TokenID: "document-token", JobID: next.JobID, Kind: domain.DocumentKindResume}
	deadline := time.After(8 * time.Second)
	for {
		status, err := e.Store.DocumentAIStatus(t.Context(), scope, e.Now)
		if err != nil {
			t.Fatal(err)
		}
		if status == "DONE" {
			break
		}
		select {
		case <-deadline:
			t.Fatal("later document did not finish", status)
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err := worker.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	ids, err = e.Store.QueuedUnitIDs(t.Context(), 1)
	if err != nil || len(ids) != 1 || ids[0] != unit || calls.Load() != 1 {
		t.Fatalf("disabled units: %v, provider calls: %d, err: %v", ids, calls.Load(), err)
	}
	var failed int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "MobileRegenerationAttempt" WHERE phase='FAILED_PRE_PROVIDER' AND kind='DOCUMENT_AI'`).Scan(&failed); err != nil || failed != 1 {
		t.Fatal("invalid document was not retired", failed, err)
	}
}

func TestWorkerRejectsUnclaimableRewrites(t *testing.T) {
	for _, scenario := range []string{"unit input", "document input", "archived unit", "archived document", "missing refine original"} {
		t.Run(scenario, func(t *testing.T) {
			e, _, worker, calls, _ := documentWorkerFixture(t)
			unit := scenario == "unit input" || scenario == "archived unit"
			var job string
			if unit {
				job = enqueueRewrite(t, e, "summary")
			} else {
				started, _ := startAndProcessDocument(t, e, "app-sent", domain.DocumentKindResume, "refine", "Improve summary")
				job = started.JobID
			}
			switch scenario {
			case "unit input", "document input":
				e.Exec(`UPDATE "Job" SET input='{}' WHERE id=?`, job)
			case "missing refine original":
				e.Exec(`DELETE FROM "Document" WHERE id='doc-resume'`)
			default:
				e.Exec(`UPDATE "Application" SET "archivedAt"=? WHERE id='app-sent'`, e.Now)
			}
			process := worker.ProcessDocument
			if unit {
				process = worker.Process
			}
			if err := process(t.Context(), job); err == nil {
				t.Fatal("expected claim refusal")
			}
			var phase, status string
			var dispatched bool
			err := e.DB.QueryRow(`SELECT a.phase,j.status,a."providerStarted" FROM "MobileRegenerationAttempt" a JOIN "Job" j ON j.id=a."jobId"`).Scan(&phase, &status, &dispatched)
			if err != nil || phase != "FAILED_PRE_PROVIDER" || status != "FAILED" || dispatched || calls.Load() != 0 {
				t.Fatalf("unclaimable head: phase=%s status=%s dispatched=%t calls=%d err=%v", phase, status, dispatched, calls.Load(), err)
			}
			if err := process(t.Context(), job); err != nil {
				t.Fatal("terminal job was retried", err)
			}
		})
	}
}

// Fail before the provider boundary so both queued edits still refer to the
// same revision. A busy unit queue must yield to every other enabled queue.
func TestWorkerRotatesAllQueuesAtConcurrencyOne(t *testing.T) {
	e, score := storetest.SeedMobileScore(t)
	e.SeedDocuments()
	e.Exec(`UPDATE "PersonalToken" SET hash='score-fixture' WHERE id='mobile-score-token'`)
	translation := storetest.SeedProfileTranslation(t, e)
	e.Exec(`UPDATE "PersonalToken" SET hash='translation-fixture' WHERE id='translation-token'`)
	e.Exec(`INSERT INTO "PersonalToken" (id,name,hash,"passwordFingerprint","readOnly","createdAt") VALUES ('document-token','Documents','document-fixture','fixture',FALSE,?)`, e.Now)
	if _, err := e.Store.BeginProfileTranslation(t.Context(), translation, e.Now); err != nil {
		t.Fatal(err)
	}
	if _, err := e.Store.StartMobilePositionScore(t.Context(), score, e.Now); err != nil {
		t.Fatal(err)
	}
	enqueueRewrite(t, e, "summary")
	enqueueRewrite(t, e, "experience:1")
	startAndProcessDocument(t, e, "app-empty", domain.DocumentKindResume, "generate", "")
	order := make(chan string, 8)
	refused := errors.New("fixture stopped before dispatch")
	worker, err := jobs.NewUnitWorker(e.Store, func(context.Context, store.UnitExecution, jobs.BeforeProvider) (store.UnitAnswer, error) {
		order <- "unit"
		return store.UnitAnswer{}, refused
	}, 1, 10*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.EnableDocumentGeneration(func(context.Context, store.DocumentExecution, jobs.BeforeDocumentProvider) (store.DocumentAnswer, error) {
		order <- "document"
		return store.DocumentAnswer{}, refused
	}); err != nil {
		t.Fatal(err)
	}
	if err := worker.EnableMobileScoring(func(context.Context, store.MobileScoreExecution, jobs.BeforeProvider) (store.ScoreAnswer, error) {
		order <- "score"
		return store.ScoreAnswer{}, refused
	}); err != nil {
		t.Fatal(err)
	}
	if err := worker.EnableProfileTranslation(func(context.Context, store.TranslationExecution, jobs.BeforeProvider) (store.TranslatableProfile, error) {
		order <- "translation"
		return store.TranslatableProfile{}, refused
	}); err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(t.Context(), jobs.EnabledQueues{Units: true, Documents: true, Scores: true, Translations: true}); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := worker.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	deadline := time.After(8 * time.Second)
	for i, want := range []string{"unit", "document", "score", "translation", "unit"} {
		select {
		case got := <-order:
			if got != want {
				t.Fatalf("claim %d: got %s, want %s", i, got, want)
			}
		case <-deadline:
			t.Fatalf("claim %d: queue %s did not run", i, want)
		}
	}
}
