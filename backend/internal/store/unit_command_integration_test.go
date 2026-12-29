//go:build integration

package store_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestWorkerLeaseTakeoverFencesLateWrites(t *testing.T) {
	e, request, _ := unitFixture(t)
	id := startUnit(t, e, request).JobID
	old, releaseOld, err := e.Store.AcquireWorkerLease(t.Context(), "ai")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseOld()
	execution, ok, err := e.Store.ClaimUnit(old, id, e.Now)
	if err != nil || !ok {
		t.Fatal("first claim", err)
	}
	portal, releasePortal, err := e.Store.AcquireWorkerLease(t.Context(), "portal")
	if err != nil {
		t.Fatal(err)
	}
	defer releasePortal()
	e.Exec(`UPDATE "GoWorkerLease" SET expires=0 WHERE queue='ai'`)
	if err := e.Store.ReserveUnitProvider(old, execution, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expired owner reserved the provider: %v", err)
	}
	next, releaseNext, err := e.Store.AcquireWorkerLease(t.Context(), "ai")
	if err != nil {
		t.Fatal(err)
	}
	defer releaseNext()
	select {
	case <-old.Done():
	case <-time.After(25 * time.Second):
		t.Fatal("renewal failure did not cancel old worker")
	}
	if portal.Err() != nil || next.Err() != nil {
		t.Fatal("unrelated lease cancelled")
	}
	if _, err := e.Store.StopUnit(context.WithoutCancel(old), id, "RUNNING", e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("expired cleanup modified the job: %v", err)
	}
	releaseOld()
	if err := e.Store.RecoverGoJobs(next, e.Now, false, true); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.ReserveUnitProvider(next, execution, e.Now); err != nil {
		t.Fatalf("disabled recovery changed unit or stale release removed new lease: %v", err)
	}
	if err := e.Store.RecoverGoJobs(next, e.Now, true, false); err != nil {
		t.Fatal(err)
	}
	var phase string
	if err := e.DB.QueryRow(`SELECT phase FROM "MobileRegenerationAttempt"`).Scan(&phase); err != nil || phase != "QUARANTINED" {
		t.Fatalf("takeover phase %s: %v", phase, err)
	}
}

func unitFixture(t *testing.T) (*storetest.Env, store.UnitStartRequest, domain.Document) {
	e := storetest.New(t)
	e.SeedDocuments()
	e.Exec(`INSERT INTO "PersonalToken" (id,name,hash,"passwordFingerprint","readOnly","createdAt") VALUES
		('token-1','Unit fixture','0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef','fixture-fingerprint',FALSE,?)`, e.Now.Add(-time.Hour))
	doc, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	request := store.UnitStartRequest{
		Scope:            domain.UnitRegenerationScope{ProfileID: "profile-1", ApplicationID: "app-sent", TokenID: "token-1", UnitID: "summary", Kind: domain.DocumentKindResume},
		ExpectedRevision: doc.UpdatedAt.UTC().Format(time.RFC3339Nano), IdempotencyKey: "test-request-123456", Now: e.Now,
	}
	return e, request, doc
}

func startUnit(t *testing.T, e *storetest.Env, request store.UnitStartRequest) store.UnitStartResult {
	t.Helper()
	started, err := e.Store.StartUnitRegeneration(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	return started
}

func claimUnit(t *testing.T, e *storetest.Env, job string) store.UnitExecution {
	t.Helper()
	execution, claimed, err := e.Store.ClaimUnit(t.Context(), job, e.Now.Add(time.Second))
	if err != nil || !claimed {
		t.Fatalf("ClaimUnit() claimed = %v, error = %v", claimed, err)
	}
	return execution
}

func TestGoUnitStartReplaysAndClaimsOnce(t *testing.T) {
	e, request, _ := unitFixture(t)
	started := startUnit(t, e, request)
	if !started.Created || started.Replayed || started.JobID == "" {
		t.Fatalf("start = %+v", started)
	}
	replayed := startUnit(t, e, request)
	if replayed.JobID != started.JobID || replayed.Created || !replayed.Replayed {
		t.Fatalf("replay = %+v", replayed)
	}
	otherKey := request
	otherKey.IdempotencyKey += "-other"
	followed, followErr := e.Store.StartUnitRegeneration(t.Context(), otherKey)
	if followErr != nil {
		t.Fatal(followErr)
	}
	if followed.JobID != started.JobID || followed.Created || followed.Replayed {
		t.Fatalf("follow = %+v", followed)
	}
	execution := claimUnit(t, e, followed.JobID)
	if execution.From != "Current summary" || execution.ProfileID != "profile-1" {
		t.Fatalf("scope = %+v", execution)
	}
	_, second, err := e.Store.ClaimUnit(t.Context(), followed.JobID, e.Now.Add(2*time.Second))
	if err != nil || second {
		t.Fatalf("second claim = %v, %v", second, err)
	}
	ids, err := e.Store.QueuedUnitIDs(t.Context(), 10)
	if err != nil || len(ids) != 0 {
		t.Fatalf("claimed job remained queued: %v, %v", ids, err)
	}
	e.Exec(`INSERT INTO "Job" (id,type,key,"applicationId",input,status,"createdAt","updatedAt")
		VALUES ('legacy-worker','regenerate-unit','units:app-sent','app-sent',
		'{"applicationId":"app-sent","document":"RESUME","unitId":"summary","from":"legacy"}','QUEUED',?,?)`, e.Now, e.Now)
	ids, err = e.Store.QueuedUnitIDs(t.Context(), 10)
	if err != nil || len(ids) != 0 {
		t.Fatalf("legacy job adopted: %v, %v", ids, err)
	}
}

func TestGoUnitStartGuardsIdentityFreshnessAndScope(t *testing.T) {
	e, request, _ := unitFixture(t)
	startUnit(t, e, request)
	changedKey := request
	changedKey.Scope.UnitID = "experience:1"
	if _, err := e.Store.StartUnitRegeneration(t.Context(), changedKey); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("payload error = %v", err)
	}
	stale := request
	stale.IdempotencyKey += "-stale"
	stale.ExpectedRevision = "2026-12-20T10:15:30.123Z"
	if _, err := e.Store.StartUnitRegeneration(t.Context(), stale); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale error = %v", err)
	}
	wrongProfile := request
	wrongProfile.Scope.ProfileID = "profile-2"
	wrongProfile.IdempotencyKey += "-profile"
	if _, err := e.Store.StartUnitRegeneration(t.Context(), wrongProfile); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("profile error = %v", err)
	}
	unauthorized := request
	unauthorized.Scope.TokenID = "no-such-token"
	unauthorized.IdempotencyKey += "-token"
	if _, err := e.Store.StartUnitRegeneration(t.Context(), unauthorized); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatalf("token error = %v", err)
	}
}

func TestGoUnitCommitWritesDocumentVersionResultAndAttemptAtomically(t *testing.T) {
	t.Run("sent", func(t *testing.T) { checkUnitCommit(t, false) })
	t.Run("draft", func(t *testing.T) { checkUnitCommit(t, true) })
}

func checkUnitCommit(t *testing.T, draft bool) {
	e, request, before := unitFixture(t)
	check := checkSendRevision(t, e, "app-sent", draft)
	started := startUnit(t, e, request)
	execution := claimUnit(t, e, started.JobID)
	if execution.Changed {
		t.Fatal("unchanged fixture was marked changed")
	}
	if err := e.Store.ReserveUnitProvider(t.Context(), execution, e.Now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.ReserveUnitProvider(t.Context(), execution, e.Now.Add(2*time.Second)); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second reservation = %v", err)
	}
	execution.ProviderStarted = true
	unverified := []string{"Check this"}
	answer := store.UnitAnswer{Text: "Rewritten summary", Unverified: &unverified, PromptVersion: "regenerate-unit@7+own"}
	outcome, err := e.Store.CompleteUnit(t.Context(), execution, answer, e.Now.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if outcome.Outcome != "rewritten" || outcome.Previous.Text != "Current summary" || outcome.Unit.Text != answer.Text {
		t.Fatalf("outcome = %+v", outcome)
	}
	check()
	document, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	if document.Units[0].Text != answer.Text || document.VersionCount != before.VersionCount+1 {
		t.Fatalf("saved doc = %+v", document)
	}
	versions, err := e.Store.ListDocumentVersions(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || len(versions) == 0 {
		t.Fatalf("versions = %v, %v", versions, err)
	}
	latest, err := e.Store.GetDocumentVersion(t.Context(), domain.DocumentVersionScope{ApplicationID: "app-sent", ProfileID: "profile-1", Kind: domain.DocumentKindResume, VersionID: versions[0].ID})
	if err != nil {
		t.Fatal(err)
	}
	if latest.Cause != domain.VersionCauseRegenerated || latest.Detail != "Summary" || *latest.WrittenWith != answer.PromptVersion {
		t.Fatalf("metadata = %+v", latest)
	}
	status, err := e.Store.UnitRegenerationStatus(t.Context(), domain.UnitRegenerationScope{JobID: started.JobID, ProfileID: "profile-1", ApplicationID: "app-sent", TokenID: "token-1", Kind: domain.DocumentKindResume, UnitID: "summary"}, e.Now.Add(4*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if status.Status != "DONE" || status.Outcome == nil || *status.Outcome != "rewritten" || status.OutcomeUnknown {
		t.Fatalf("status = %+v", status)
	}
	if _, err := e.Store.CompleteUnit(t.Context(), execution, answer, e.Now.Add(4*time.Second)); err == nil {
		t.Fatal("duplicate completion permitted")
	}
}

func TestGoUnitConcurrentCommitsAllowIndependentUndo(t *testing.T) {
	e, request, _ := unitFixture(t)
	e.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL WHERE id='app-sent'`)
	e.Exec(`UPDATE "Document" SET units='[{"id":"summary","label":"Summary","text":"Before","serves":[],"unverified":[]},{"id":"experience:1","text":"Before","label":"Role"}]' WHERE id='doc-resume'`)
	e.Exec(`UPDATE "DocumentVersion" SET "createdAt"=? WHERE id='ver-new'`, e.Now.Add(time.Hour))
	jobs := map[string]string{}
	var executions []store.UnitExecution
	for _, id := range []string{"summary", "experience:1"} {
		request.Scope.UnitID = id
		request.IdempotencyKey += "x"
		job := startUnit(t, e, request).JobID
		jobs[id] = job
		execution := claimUnit(t, e, job)
		if err := e.Store.ReserveUnitProvider(t.Context(), execution, e.Now.Add(2*time.Second)); err != nil {
			t.Fatal(err)
		}
		execution.ProviderStarted = true
		executions = append(executions, execution)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	now := e.Now.Add(3 * time.Second)
	for _, execution := range executions {
		go func() {
			<-start
			_, err := e.Store.CompleteUnit(t.Context(), execution, store.UnitAnswer{Text: "New " + execution.Scope.UnitID, PromptVersion: "fixture"}, now)
			results <- err
		}()
	}
	close(start)
	for range executions {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	doc, editor, err := e.Store.GetEditorDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume, store.EditorOptions{UndoToken: "token-1", Parts: true}, now)
	if err != nil || editor.Parts == nil || len(editor.UndoRewrites) != 2 || doc.VersionCount != 4 {
		t.Fatal("lost one of two rewrites", editor, err)
	}
	for _, id := range []string{"summary", "experience:1"} {
		if editor.UndoRewrites[id] != jobs[id] {
			t.Fatal("wrong rewrite", editor)
		}
		app, err := e.Store.GetApplication(t.Context(), "app-sent", "profile-1")
		if err != nil {
			t.Fatal(err)
		}
		versions, err := e.Store.ListDocumentVersions(t.Context(), "app-sent", "profile-1", doc.Kind)
		if err != nil || !versions[0].CreatedAt.After(versions[1].CreatedAt) {
			t.Fatal("ambiguous versions", err)
		}
		undo := domain.DocumentChangeRequest{ApplicationID: "app-sent", ProfileID: "profile-1", Kind: doc.Kind, DocumentID: doc.ID,
			ExpectedApplicationRevision: app.UpdatedAt, ExpectedDocumentRevision: doc.UpdatedAt, ExpectedLatestVersionID: &versions[0].ID,
			IdempotencyKey: "undo-concurrent-" + id, Change: domain.DocumentChange{Operation: "undoRewrite", JobID: jobs[id], UnitID: id}}
		if _, err := e.Store.ChangeDocument(t.Context(), "token-1", undo, now); err != nil {
			t.Fatal(err)
		}
		doc, editor, err = e.Store.GetEditorDocument(t.Context(), "app-sent", "profile-1", doc.Kind, store.EditorOptions{UndoToken: "token-1"}, now)
		if err != nil || editor.UndoRewrites[id] != "" {
			t.Fatal("undo still available", err)
		}
	}
	if doc.Units[0].Serves == nil || doc.Units[0].Unverified == nil || doc.Units[0].Text != "Before" || doc.Units[1].Text != "Before" || doc.VersionCount != 6 {
		t.Fatal("explicit empty arrays lost", doc)
	}
}

func TestGoUnitUnknownMetadataBlocksRewrite(t *testing.T) {
	e, request, _ := unitFixture(t)
	const invalid = `UPDATE "Document" SET units='[{"id":"summary","label":"Summary","text":"Current summary"},{"id":"other","label":"Role","text":"Before","unknown":true}]' WHERE id='doc-resume'`
	const valid = `UPDATE "Document" SET units='[{"id":"summary","label":"Summary","text":"Current summary"}]' WHERE id='doc-resume'`
	e.Exec(invalid)
	if _, err := e.Store.StartUnitRegeneration(t.Context(), request); !errors.Is(err, store.ErrConflict) {
		t.Fatal("accepted lossy rewrite", err)
	}
	e.Exec(valid)
	job := startUnit(t, e, request).JobID
	e.Exec(invalid)
	if _, claimed, err := e.Store.ClaimUnit(t.Context(), job, e.Now); claimed || !errors.Is(err, store.ErrLegacyExecution) {
		t.Fatal("claimed lossy rewrite", err)
	}
	e.Exec(valid)
	execution := claimUnit(t, e, job)
	e.Exec(invalid)
	if err := e.Store.ReserveUnitProvider(t.Context(), execution, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("reserved lossy rewrite", err)
	}
	e.Exec(valid)
	if err := e.Store.ReserveUnitProvider(t.Context(), execution, e.Now); err != nil {
		t.Fatal(err)
	}
	execution.ProviderStarted = true
	e.Exec(invalid)
	if _, err := e.Store.CompleteUnit(t.Context(), execution, store.UnitAnswer{Text: "New", PromptVersion: "fixture"}, e.Now); !errors.Is(err, store.ErrLegacyExecution) {
		t.Fatal("committed lossy rewrite", err)
	}
	var units string
	if err := e.DB.QueryRow(`SELECT units FROM "Document" WHERE id='doc-resume'`).Scan(&units); err != nil || !strings.Contains(units, `"unknown"`) {
		t.Fatal("lost metadata", err)
	}
}

func TestGoUnitChangedBeforeCommitNeverOverwrites(t *testing.T) {
	e, request, _ := unitFixture(t)
	started := startUnit(t, e, request)
	execution := claimUnit(t, e, started.JobID)
	units := `[{"id":"summary","label":"Summary","text":"A user edit","serves":[{"line":"Current summary","requirements":["Go"]}]},{"id":"experience:1","label":"Role","text":"Led Go projects"}]`
	e.Exec(`UPDATE "Document" SET units=? WHERE id='doc-resume'`, units)
	outcome, err := e.Store.CompleteUnit(t.Context(), execution, store.UnitAnswer{}, e.Now.Add(time.Second))
	if err != nil || outcome.Outcome != "changed" {
		t.Fatalf("outcome = %+v, error = %v", outcome, err)
	}
	doc, _ := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if doc.Units[0].Text != "A user edit" {
		t.Fatalf("user edit overwritten: %+v", doc.Units[0])
	}
}

func TestGoUnitRechecksPermissionBeforeDispatchAndCommit(t *testing.T) {
	e, request, _ := unitFixture(t)
	exec := claimUnit(t, e, startUnit(t, e, request).JobID)
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	if err := e.Store.ReserveUnitProvider(t.Context(), exec, e.Now); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatalf("read-only reservation: %v", err)
	}
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	if err := e.Store.ReserveUnitProvider(t.Context(), exec, e.Now); err != nil {
		t.Fatal(err)
	}
	exec.ProviderStarted = true
	e.Exec(`DELETE FROM "MobileRequest" WHERE "resourceId"=?`, exec.Scope.JobID)
	if _, err := e.Store.CompleteUnit(t.Context(), exec, store.UnitAnswer{Text: "Late", PromptVersion: "regenerate-unit@7"}, e.Now); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("missing receipt: %v", err)
	}
}

func TestGoUnitAndDocumentRefuseLegacyBatch(t *testing.T) {
	e, unit, _ := unitFixture(t)
	d, document, _ := documentFixture(t, "app-empty")
	for _, status := range []string{"QUEUED", "RUNNING"} {
		for _, fixture := range []*storetest.Env{e, d} {
			app := "app-sent"
			if fixture == d {
				app = "app-empty"
			}
			fixture.SeedJob(storetest.JobFixture{ID: "batch-" + status, ApplicationID: app, Key: "batch-" + status, Type: "write-documents", Status: status, Input: `{}`})
		}
		if _, err := e.Store.StartUnitRegeneration(t.Context(), unit); !errors.Is(err, store.ErrLegacyExecution) {
			t.Fatalf("unit with %s batch: %v", status, err)
		}
		if _, err := d.Store.StartDocumentJob(t.Context(), document); !errors.Is(err, store.ErrLegacyExecution) {
			t.Fatalf("document with %s batch: %v", status, err)
		}
		for _, fixture := range []*storetest.Env{e, d} {
			fixture.Exec(`UPDATE "Job" SET status='DONE' WHERE type='write-documents'`)
		}
	}
	u := claimUnit(t, e, startUnit(t, e, unit).JobID)
	started, err := d.Store.StartDocumentJob(t.Context(), document)
	if err != nil {
		t.Fatal(err)
	}
	full, claimed, err := d.Store.ClaimDocument(t.Context(), started.JobID, d.Now)
	if err != nil || !claimed {
		t.Fatal("claim", err)
	}
	snapshot, err := d.Store.DocumentProfileSnapshot(t.Context(), full)
	if err != nil {
		t.Fatal(err)
	}
	full.SourceFingerprint = snapshot.Fingerprint
	for _, fixture := range []*storetest.Env{e, d} {
		fixture.Exec(`UPDATE "Job" SET status='RUNNING' WHERE id='batch-RUNNING'`)
	}
	if err := e.Store.ReserveUnitProvider(t.Context(), u, e.Now); !errors.Is(err, store.ErrLegacyExecution) {
		t.Fatal("batch appeared before unit dispatch", err)
	}
	if err := d.Store.ReserveDocumentProvider(t.Context(), full, d.Now); !errors.Is(err, store.ErrLegacyExecution) {
		t.Fatal("batch appeared before document dispatch", err)
	}
}

func TestGoUnitReservationRequiresOriginalAttemptScope(t *testing.T) {
	e, request, _ := unitFixture(t)
	id := startUnit(t, e, request).JobID
	execution := claimUnit(t, e, id)
	e.Exec(`UPDATE "MobileRegenerationAttempt" SET "unitId"='experience:1' WHERE "jobId"=?`, id)
	if err := e.Store.ReserveUnitProvider(t.Context(), execution, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("changed unit scope dispatched: %v", err)
	}
	e.Exec(`UPDATE "MobileRegenerationAttempt" SET "unitId"='summary',"applicationId"='app-other' WHERE "jobId"=?`, id)
	if err := e.Store.ReserveUnitProvider(t.Context(), execution, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("changed application dispatched: %v", err)
	}
	e.Exec(`UPDATE "MobileRegenerationAttempt" SET "applicationId"='app-sent' WHERE "jobId"=?`, id)
	if err := e.Store.ReserveUnitProvider(t.Context(), execution, e.Now); err != nil {
		t.Fatal("original scope could not reserve", err)
	}
	if stopped, err := e.Store.StopGoJob(t.Context(), id, "QUEUED", e.Now); err != nil || stopped {
		t.Fatal("late rejection stopped a running job", err)
	}
}

func TestGoUnitUnknownAndPreProviderOutcomeCannotBeOverwritten(t *testing.T) {
	e, request, _ := unitFixture(t)
	stopped, err := e.Store.StopUnit(t.Context(), startUnit(t, e, request).JobID, "QUEUED", e.Now.Add(time.Second))
	if err != nil || !stopped {
		t.Fatalf("queued stop = %v, %v", stopped, err)
	}
	var phase string
	if err := e.DB.QueryRow(`SELECT phase FROM "MobileRegenerationAttempt" WHERE "applicationId"='app-sent'`).Scan(&phase); err != nil {
		t.Fatal(err)
	}
	if phase != "FAILED_PRE_PROVIDER" {
		t.Fatalf("pre-provider phase = %q", phase)
	}

	other, nextRequest, _ := unitFixture(t)
	nextRequest.IdempotencyKey = "second-test-request-123456"
	execution := claimUnit(t, other, startUnit(t, other, nextRequest).JobID)
	if err := other.Store.ReserveUnitProvider(t.Context(), execution, other.Now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	execution.ProviderStarted = true
	stopped, err = other.Store.StopUnit(t.Context(), execution.Scope.JobID, "RUNNING", other.Now.Add(3*time.Second))
	if err != nil || !stopped {
		t.Fatalf("provider stop = %v, %v", stopped, err)
	}
	if _, err := other.Store.CompleteUnit(t.Context(), execution, store.UnitAnswer{Text: "Late output", PromptVersion: "regenerate-unit@7"}, other.Now.Add(4*time.Second)); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale completion error = %v", err)
	}
	if err := other.DB.QueryRow(unitSQLParam(`SELECT phase FROM "MobileRegenerationAttempt" WHERE "jobId"=?`), execution.Scope.JobID).Scan(&phase); err != nil {
		t.Fatal(err)
	}
	if phase != "QUARANTINED" {
		t.Fatalf("phase = %q, want QUARANTINED", phase)
	}
	status, err := other.Store.UnitRegenerationStatus(t.Context(), execution.Scope, other.Now.Add(5*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if !status.OutcomeUnknown || status.Status != "FAILED" {
		t.Fatalf("status = %+v", status)
	}
}

func TestGoUnitRecoveryLeavesPreparedAndQueuedJobsCorrect(t *testing.T) {
	e, request, _ := unitFixture(t)
	request.IdempotencyKey = "queued-request-123456"
	first := startUnit(t, e, request)
	if err := e.Store.RecoverGoUnits(t.Context(), e.Now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	execution := claimUnit(t, e, first.JobID)
	if err := e.Store.RecoverGoUnits(t.Context(), e.Now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	status, err := e.Store.UnitRegenerationStatus(t.Context(), execution.Scope, e.Now.Add(3*time.Second))
	if err != nil || status.Status != "FAILED" || status.OutcomeUnknown {
		t.Fatalf("recovery status = %+v, %v", status, err)
	}
}

func unitSQLParam(query string) string {
	if os.Getenv("DOSSIER_TEST_POSTGRES_URL") != "" {
		return strings.Replace(query, "?", "$1", 1)
	}
	return query
}
