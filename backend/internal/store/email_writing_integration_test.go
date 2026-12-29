//go:build integration

package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func TestEmailWritingWebUndo(t *testing.T) {
	e, r := emailFixture(t)
	ctx := t.Context()
	s := e.Store.WithWebDocumentAI("fixture-fingerprint").WithEmailWriting()
	r.Now = time.Now().UTC()
	const owner = "web_0123456789abcdef0123456789abcdef"
	const other = "web_1123456789abcdef0123456789abcdef"
	for _, token := range []string{owner, other} {
		if err := s.StartWebSession(ctx, token, r.Now, r.Now.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	e.Exec(`UPDATE "Document" SET "writtenWith"='' WHERE id='mail'`)
	r.Scope.TokenID, r.Operation, r.Request = owner, "writeEmail", ""
	job, err := s.StartDocumentJob(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	exec, ok, err := s.ClaimDocument(ctx, job.JobID, r.Now)
	if err != nil || !ok || exec.Changed {
		t.Fatal("claim", err)
	}
	profile, err := s.DocumentProfileSnapshot(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	exec.SourceFingerprint = profile.Fingerprint
	if err := s.ReserveDocumentProvider(ctx, exec, r.Now); err != nil {
		t.Fatal(err)
	}
	exec.ProviderStarted = true
	answer := store.DocumentAnswer{PromptVersion: "write-email@3", Units: []domain.DocumentUnit{
		{ID: "subject", Label: "Subject", Text: "New"}, {ID: "body", Label: "Body", Text: "Replacement"},
	}}
	if _, err := s.CompleteDocument(ctx, exec, answer, r.Now); err != nil {
		t.Fatal(err)
	}
	app, err := s.GetApplication(ctx, "app-empty", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	versions, err := s.ListDocumentVersions(ctx, "app-empty", "profile-1", r.Scope.Kind)
	if err != nil || len(versions) != 2 {
		t.Fatal("history", err)
	}
	editor := func(db *store.Store, token, want string) domain.Document {
		t.Helper()
		doc, controls, err := db.GetEditorDocument(ctx, "app-empty", "profile-1", r.Scope.Kind, store.EditorOptions{UndoToken: token}, r.Now)
		if err != nil || controls.UndoEmailJobID != want {
			t.Fatal("unexpected undo visibility", err)
		}
		return doc
	}
	doc := editor(s, owner, job.JobID)
	change := domain.DocumentChangeRequest{
		ApplicationID: "app-empty", ProfileID: "profile-1", DocumentID: doc.ID, Kind: doc.Kind,
		ExpectedApplicationRevision: app.UpdatedAt, ExpectedDocumentRevision: doc.UpdatedAt, ExpectedLatestVersionID: &versions[0].ID,
		IdempotencyKey: "undo-web-email-0001", Change: domain.DocumentChange{Operation: "undoEmailRewrite", JobID: job.JobID},
	}
	refuse := func(db *store.Store, token string) {
		t.Helper()
		editor(db, token, "")
		if replay, err := db.ChangeDocument(ctx, token, change, r.Now); replay || !errors.Is(err, store.ErrConflict) {
			t.Fatal("unsafe undo", err)
		}
	}
	refuse(s, other)
	refuse(s.WithWebDocumentAI("changed"), owner)
	e.Exec(`UPDATE "MobileRegenerationAttempt" SET "supersededAt"=? WHERE "jobId"=?`, r.Now, job.JobID)
	refuse(s, owner)
	e.Exec(`UPDATE "MobileRegenerationAttempt" SET "supersededAt"=NULL WHERE "jobId"=?`, job.JobID)
	e.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash") VALUES (?,'pending')`, "application:"+auth.HashToken("app-empty"))
	refuse(s, owner)
	e.Exec(`DELETE FROM "GmailReplyDelivery" WHERE "bodyHash"='pending'`)
	e.Exec(`UPDATE "DocumentVersion" SET units=`+e.JSONPlaceholder()+` WHERE id=?`, strings.Replace(emailSource, "Message", "Changed", 1), versions[1].ID)
	refuse(s, owner)
	e.Exec(`UPDATE "DocumentVersion" SET units=`+e.JSONPlaceholder()+` WHERE id=?`, emailSource, versions[1].ID)
	e.Exec(`UPDATE "DocumentVersion" SET id='replaced' WHERE id=?`, versions[1].ID)
	refuse(s, owner)
	e.Exec(`UPDATE "DocumentVersion" SET id=? WHERE id='replaced'`, versions[1].ID)
	e.Exec(`INSERT INTO "Job" (id,type,"key","applicationId",input,status,"createdAt","updatedAt") VALUES ('competing','refine','different','app-empty','{}','RUNNING',?,?)`, r.Now, r.Now)
	refuse(s, owner)
	e.Exec(`DELETE FROM "Job" WHERE id='competing'`)
	for _, want := range []bool{false, true} {
		if replay, err := s.ChangeDocument(ctx, owner, change, r.Now); err != nil || replay != want {
			t.Fatal("undo or replay", replay, err)
		}
	}
	restored := editor(s, owner, "")
	if restored.VersionCount != 3 || restored.WrittenWith == nil || *restored.WrittenWith != "" || restored.Units[2].Text != "Message" {
		t.Fatal("lost empty generator or previous version")
	}
	if err := s.EndWebSession(ctx, owner); err != nil {
		t.Fatal(err)
	}
	if replay, err := s.ChangeDocument(ctx, owner, change, r.Now); replay || !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("revoked replay", err)
	}
}

func TestEmailWritingFences(t *testing.T) {
	e, r := emailFixture(t)
	ctx := t.Context()
	s := e.Store.WithEmailWriting()
	paused := e.Store.WithEmailRefinement()
	r.Operation, r.Request = "writeEmail", ""
	if _, err := paused.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("paused start", err)
	}
	job, err := s.StartDocumentJob(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if ids, err := paused.QueuedDocumentIDs(ctx, 1); err != nil || len(ids) > 0 {
		t.Fatal("paused queue", ids, err)
	}
	if _, ok, err := paused.ClaimDocument(ctx, job.JobID, e.Now); ok || !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("paused claim", err)
	}
	exec, ok, err := s.ClaimDocument(ctx, job.JobID, e.Now)
	if err != nil || !ok || exec.Changed || exec.Operation != store.DocumentWriteEmail {
		t.Fatal("claim", err)
	}
	profile, err := s.DocumentProfileSnapshot(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	exec.SourceFingerprint = profile.Fingerprint
	addLetter := func() {
		e.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES ('new-letter','app-empty','COVER_LETTER',`+e.JSONPlaceholder()+`,?)`, `[{"id":"paragraph:1","label":"Opening","text":"New wording"}]`, e.Now)
	}
	removeLetter := func() { e.Exec(`DELETE FROM "Document" WHERE id='new-letter'`) }
	addLetter()
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("new letter dispatched", err)
	}
	removeLetter()
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); err != nil {
		t.Fatal(err)
	}
	exec.ProviderStarted = true
	answer := store.DocumentAnswer{PromptVersion: "write-email@3", ContactEmail: "spoof@example.invalid", Units: []domain.DocumentUnit{
		{ID: "subject", Label: "Subject", Text: "New"}, {ID: "body", Label: "Message", Text: "Replacement"},
	}}
	refuse := func() {
		t.Helper()
		if _, err := s.CompleteDocument(ctx, exec, answer, e.Now); !errors.Is(err, store.ErrConflict) {
			t.Fatal("stale completion", err)
		}
	}
	e.Exec(`UPDATE "Document" SET "writtenWith"='changed' WHERE id='mail'`)
	refuse()
	e.Exec(`UPDATE "Document" SET "writtenWith"=NULL WHERE id='mail'`)
	addLetter()
	refuse()
	removeLetter()
	e.Exec(`UPDATE "Document" SET units=`+e.JSONPlaceholder()+` WHERE id='mail'`, strings.Replace(emailSource, "Message", "Changed", 1))
	refuse()
	e.Exec(`UPDATE "Document" SET units=`+e.JSONPlaceholder()+` WHERE id='mail'`, emailSource)
	e.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-empty'`, e.Now)
	refuse()
	e.Exec(`UPDATE "Application" SET "sentAt"=NULL WHERE id='app-empty'`)
	if err := paused.RecoverGoJobs(ctx, e.Now, false, true); err != nil {
		t.Fatal(err)
	}
	if _, err := paused.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, e.Now); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("paused receipt", err)
	}
	if status, err := s.DocumentAIStatus(ctx, exec.Scope, e.Now); err != nil || status != "RUNNING" {
		t.Fatal("disabled writer recovered job", status, err)
	}
	if err := s.RecoverGoJobs(ctx, e.Now, false, true); err != nil {
		t.Fatal(err)
	}
	if got, err := s.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, e.Now); err != nil || got.Status != "UNKNOWN" {
		t.Fatal("lost quarantine", got, err)
	}
	refuse()
	doc, err := s.GetDocument(ctx, "app-empty", "profile-1", domain.DocumentKindEmail)
	if err != nil || doc.VersionCount != 0 || doc.Units[2].Text != "Message" {
		t.Fatal("partial rewrite", err)
	}
}

func TestEmailWritingStartup(t *testing.T) {
	e, r, _ := documentFixture(t, "app-empty")
	ctx := t.Context()
	s := e.Store.WithEmailWriting()
	r.Operation, r.Scope.Kind = "writeEmail", domain.DocumentKindEmail
	e.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL WHERE id='app-empty'`)
	e.Exec(`INSERT INTO "Startup"(id,source,"externalId",company,roles,emails,links,reasons,"profileId","applicationId","updatedAt")
		VALUES ('startup','HN','synthetic','Synthetic','[]',`+e.JSONPlaceholder()+`,'[]','[]','profile-1','app-empty',?)`, `[{"email":"hiring@example.invalid","label":"Hiring"}]`, e.Now)
	job, err := s.StartDocumentJob(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	exec, ok, err := s.ClaimDocument(ctx, job.JobID, e.Now)
	if err != nil || !ok || exec.Email.StartupAddress != "hiring@example.invalid" {
		t.Fatal("claim", err)
	}
	snapshot, err := s.DocumentProfileSnapshot(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	exec.SourceFingerprint = snapshot.Fingerprint
	e.Exec(`UPDATE "Startup" SET "profileId"='profile-2' WHERE id='startup'`)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("foreign address", err)
	}
	e.Exec(`UPDATE "Startup" SET "profileId"='profile-1' WHERE id='startup'`)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); err != nil {
		t.Fatal(err)
	}
	exec.ProviderStarted = true
	answer := store.DocumentAnswer{PromptVersion: "write-email@3", ContactEmail: "spoof@example.invalid", Units: []domain.DocumentUnit{
		{ID: "subject", Label: "Subject", Text: "New"}, {ID: "body", Label: "Message", Text: "Body"},
	}}
	if _, err := s.CompleteDocument(ctx, exec, answer, e.Now); err != nil {
		t.Fatal(err)
	}
	doc, err := s.GetDocument(ctx, "app-empty", "profile-1", domain.DocumentKindEmail)
	if err != nil || len(doc.Units) != 3 || doc.Units[0].Text != "hiring@example.invalid" {
		t.Fatal("incorrect recipient", err)
	}
}
