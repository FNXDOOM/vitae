//go:build integration

package store_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func documentFixture(t *testing.T, app string) (*storetest.Env, store.DocumentStartRequest, domain.Document) {
	t.Helper()
	e := storetest.New(t)
	e.SeedDocuments()
	e.Exec(`INSERT INTO "PersonalToken" (id,name,hash,"passwordFingerprint","readOnly","createdAt") VALUES ('document-token','Fixture', '0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef','fixture',FALSE,?)`, e.Now)
	application, err := e.Store.GetApplication(t.Context(), app, "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	var doc domain.Document
	if app != "app-empty" {
		doc, err = e.Store.GetDocument(t.Context(), app, "profile-1", domain.DocumentKindResume)
		if err != nil {
			t.Fatal(err)
		}
	}
	return e, store.DocumentStartRequest{
		Scope:            domain.DocumentJobScope{ProfileID: "profile-1", ApplicationID: app, TokenID: "document-token", Kind: domain.DocumentKindResume},
		ExpectedRevision: application.UpdatedAt.UTC().Format(time.RFC3339Nano),
		Operation:        "generate", IdempotencyKey: "document-key-12345678", Now: e.Now,
	}, doc
}

func TestDocumentWebSessionBoundaries(t *testing.T) {
	e, request, _ := documentFixture(t, "app-empty")
	ctx := t.Context()
	web := e.Store.WithWebDocumentAI("original-password-fingerprint")
	rotated := e.Store.WithWebDocumentAI("changed-password-fingerprint")
	request.Scope.TokenID = "web_0123456789abcdef0123456789abcdef"
	request.Operation, request.Scope.Kind, request.Request = "ask", store.QuestionScope, "What is missing?"
	request.Now = time.Now().UTC()
	login := func() {
		t.Helper()
		if err := web.StartWebSession(ctx, request.Scope.TokenID, request.Now, request.Now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	logout := func() {
		t.Helper()
		if err := web.EndWebSession(ctx, request.Scope.TokenID); err != nil {
			t.Fatal(err)
		}
	}
	login()
	job, err := web.StartDocumentJob(ctx, request)
	if err != nil {
		t.Fatal(err)
	}
	scope := request.Scope
	scope.JobID = job.JobID
	if _, err := rotated.DocumentAIReceipt(ctx, scope, request.IdempotencyKey, request.Now); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("rotated receipt", err)
	}
	if _, err := rotated.DocumentAIStatus(ctx, scope, request.Now); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("rotated status", err)
	}
	if _, claimed, err := rotated.ClaimDocument(ctx, job.JobID, request.Now); claimed || !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("rotated claim", err)
	}
	if _, claimed, err := web.ClaimDocument(ctx, job.JobID, request.Now.Add(time.Hour)); claimed || !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("expired claim", err)
	}
	exec, claimed, err := web.ClaimDocument(ctx, job.JobID, request.Now)
	if err != nil || !claimed {
		t.Fatal("claim", err)
	}
	profile, err := web.DocumentProfileSnapshot(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	exec.SourceFingerprint = profile.Fingerprint
	if err := rotated.ReserveDocumentProvider(ctx, exec, request.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("rotated reservation", err)
	}
	logout()
	if err := web.ReserveDocumentProvider(ctx, exec, request.Now); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("revoked reservation", err)
	}
	// Restore this synthetic row solely to reach the post-dispatch boundary.
	login()
	if err := web.ReserveDocumentProvider(ctx, exec, request.Now); err != nil {
		t.Fatal(err)
	}
	exec.ProviderStarted = true
	answer := store.DocumentAnswer{PromptVersion: "answer-question@2", Reply: "Do not save."}
	if _, err := rotated.CompleteDocument(ctx, exec, answer, request.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("rotated completion", err)
	}
	logout()
	if _, err := web.CompleteDocument(ctx, exec, answer, request.Now); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("revoked completion", err)
	}
	if err := e.Store.RecoverGoJobs(ctx, request.Now, true, true); err != nil {
		t.Fatal(err)
	}
	var running bool
	if err := e.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "MobileRegenerationAttempt" WHERE "applicationId"='app-empty' AND phase='PROVIDER_STARTED' AND "providerStarted"=true)`).Scan(&running); err != nil || !running {
		t.Fatal("disabled browser worker changed a dispatched job", err)
	}
	if err := web.RecoverGoJobs(ctx, request.Now, false, true); err != nil {
		t.Fatal("recovery", err)
	}
	var safe bool
	if err := e.DB.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM "ChatMessage" WHERE "applicationId"='app-empty' AND role='AI') AND EXISTS(SELECT 1 FROM "MobileRegenerationAttempt" WHERE "applicationId"='app-empty' AND phase='QUARANTINED' AND "providerStarted"=true)`).Scan(&safe); err != nil || !safe {
		t.Fatal("lost quarantine or saved revoked reply", err)
	}
}

func TestDocumentCreateAndReplayUsesExactScopeAndSource(t *testing.T) {
	e, request, _ := documentFixture(t, "app-empty")
	started, err := e.Store.StartDocumentJob(t.Context(), request)
	if err != nil || !started.Created || started.Replayed || started.Status != "QUEUED" {
		t.Fatalf("created = %+v, %v", started, err)
	}
	var raw string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT input FROM "Job" WHERE id=?`), started.JobID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var input struct {
		ApplicationID string `json:"applicationId"`
		Kind          string `json:"kind"`
		Source        struct {
			ProfileID string `json:"profileId"`
			Revision  string `json:"revision"`
		} `json:"source"`
		Scope map[string]any `json:"mobileScope"`
	}
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		t.Fatal(err)
	}
	if input.ApplicationID != "app-empty" || input.Kind != "RESUME" || input.Source.ProfileID != "profile-1" || len(input.Scope) != 6 {
		t.Fatalf("job input = %+v", input)
	}
	if original, exists := input.Scope["original"]; !exists || original != nil {
		t.Fatalf("generate original was not required null: %v", original)
	}
	var typeName, owner string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT j.type,g."jobId" FROM "Job" j JOIN "GoJobExecution" g ON g."jobId"=j.id WHERE j.id=?`), started.JobID).Scan(&typeName, &owner); err != nil {
		t.Fatal(err)
	}
	if typeName != "write-document" || owner != started.JobID {
		t.Fatalf("unregistered execution: %s, %s", typeName, owner)
	}
	e.Exec(`UPDATE "Application" SET "updatedAt"=? WHERE id='app-empty'`, e.Now.Add(time.Hour))
	replayScope := request.Scope
	replayScope.JobID = started.JobID
	status, statusErr := e.Store.DocumentAIStatus(t.Context(), replayScope, request.Now)
	if statusErr != nil || status != "QUEUED" {
		t.Fatalf("replay status = %q, %v", status, statusErr)
	}
	expectedReplayed := started.JobID
	replayed, err := e.Store.StartDocumentJob(t.Context(), request)
	if err != nil || !replayed.Replayed || replayed.JobID != expectedReplayed {
		t.Fatalf("replay = %+v, %v (expected job %s)", replayed, err, expectedReplayed)
	}
	var jobs int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "Job" WHERE "applicationId"='app-empty'`).Scan(&jobs); err != nil {
		t.Fatal(err)
	}
	if jobs != 1 {
		t.Fatalf("replay created %d jobs", jobs)
	}
	blocked, whole, blockedDoc := documentFixture(t, "app-sent")
	whole.IdempotencyKey = "whole-fence-123456"
	whole.Operation = "refine"
	whole.Request = "keep the same summary"
	whole.Original = &store.DocumentOriginal{ID: blockedDoc.ID, Revision: blockedDoc.UpdatedAt.UTC().Format(time.RFC3339Nano)}
	if _, err := blocked.Store.StartDocumentJob(t.Context(), whole); err != nil {
		t.Fatal(err)
	}
	unit := store.UnitStartRequest{Scope: domain.UnitRegenerationScope{ProfileID: "profile-1", ApplicationID: "app-sent", TokenID: "document-token", Kind: domain.DocumentKindResume, UnitID: "summary"}, ExpectedRevision: blockedDoc.UpdatedAt.UTC().Format(time.RFC3339Nano), IdempotencyKey: "unit-during-doc-123456", Now: blocked.Now}
	_, err = blocked.Store.StartUnitRegeneration(t.Context(), unit)
	if !errors.Is(err, store.ErrConflict) {
		t.Fatalf("competing unit start = %v; conflict=%v legacy=%v", err, errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrLegacyExecution))
	}
}

func TestDocumentRefinementCreatesCorrelatedUserMessage(t *testing.T) {
	e, request, doc := documentFixture(t, "app-sent")
	request.Operation = "refine"
	request.Original = &store.DocumentOriginal{ID: doc.ID, Revision: doc.UpdatedAt.UTC().Format(time.RFC3339Nano)}
	request.Request = "  Tighten the summary  "
	started, err := e.Store.StartDocumentJob(t.Context(), request)
	if err != nil || !started.Created {
		t.Fatalf("created = %+v, %v", started, err)
	}
	var raw string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT input FROM "Job" WHERE id=?`), started.JobID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var input struct{ MessageID, Request, Mode string }
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		t.Fatal(err)
	}
	if input.MessageID == "" || input.Request != "Tighten the summary" || input.Mode != "change" {
		t.Fatalf("refine input = %+v", input)
	}
	var role, text, appID string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT role,text,"applicationId" FROM "ChatMessage" WHERE id=?`), input.MessageID).Scan(&role, &text, &appID); err != nil {
		t.Fatal(err)
	}
	if role != "USER" || text != "Tighten the summary" || appID != "app-sent" {
		t.Fatalf("message %s %s %s", role, text, appID)
	}
	if replayed, err := e.Store.StartDocumentJob(t.Context(), request); err != nil || !replayed.Replayed {
		t.Fatalf("refinement replay = %v", err)
	}
	var messages int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "ChatMessage" WHERE "applicationId"='app-sent'`).Scan(&messages); err != nil {
		t.Fatal(err)
	}
	if messages != 1 {
		t.Fatalf("replayed refinement created %d user messages", messages)
	}
}

func TestDocumentStartRejectsOtherOwnerLegacyQueueAndInvalidInputs(t *testing.T) {
	e, request, _ := documentFixture(t, "app-empty")
	legacy := `{"applicationId":"app-empty","document":"RESUME","unitId":"summary","from":"legacy"}`
	e.SeedJob(storetest.JobFixture{ID: "legacy-document-worker", Type: "regenerate-unit", Key: "units:app-empty", ApplicationID: "app-empty", Input: legacy})
	if _, err := e.Store.StartDocumentJob(t.Context(), request); !errors.Is(err, store.ErrLegacyExecution) {
		t.Fatalf("legacy queue adoption = %v", err)
	}
	doc, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", "RESUME")
	if err != nil {
		t.Fatal(err)
	}
	application, err := e.Store.GetApplication(t.Context(), "app-sent", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	request.Scope.ApplicationID = "app-sent"
	request.ExpectedRevision = application.UpdatedAt.UTC().Format(time.RFC3339Nano)
	request.Operation = "refine"
	request.Request = "fix typo"
	if _, err := e.Store.StartDocumentJob(t.Context(), request); !errors.Is(err, store.ErrValidation) {
		t.Fatalf("missing original accepted: %v", err)
	}
	request.Original = &store.DocumentOriginal{ID: doc.ID, Revision: doc.UpdatedAt.UTC().Format(time.RFC3339Nano)}
	request.ExpectedRevision = "2026-12-20T10:15:30.123Z"
	if _, err := e.Store.StartDocumentJob(t.Context(), request); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("stale app revision accepted: %v", err)
	}
	request.Scope.TokenID = "web_fixture"
	if _, err := e.Store.StartDocumentJob(t.Context(), request); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatalf("browser token unauthorized = %v", err)
	}
}
