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
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const emailSource = `[{"id":"to","label":"Recipient","text":"one@example.invalid"},{"id":"subject","label":"Subject","text":"First","unverified":[]},{"id":"body","label":"Body","text":"Message"}]`

func emailFixture(t *testing.T) (*storetest.Env, store.DocumentStartRequest) {
	t.Helper()
	e, r, _ := documentFixture(t, "app-empty")
	// PostgreSQL's Prisma TIMESTAMP(3) stores the UTC wall clock. Exercise
	// the equivalent offset spelling only on SQLite's text column.
	stamp := "2026-01-02T00:00:00.123Z"
	if strings.HasPrefix(e.DatabaseURL(), "file:") {
		stamp = "2026-01-02T01:00:00.123+01:00"
	}
	e.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL WHERE id='app-empty'`)
	e.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES
		('mail','app-empty','EMAIL',`+e.JSONPlaceholder()+`,?)`, emailSource, stamp)
	r.Operation, r.Scope.Kind, r.Request = "refine", domain.DocumentKindEmail, "Revise my draft"
	r.Original = &store.DocumentOriginal{ID: "mail", Revision: "2026-01-02T00:00:00.123Z"}
	return e, r
}

func claimEmail(t *testing.T, e *storetest.Env, r store.DocumentStartRequest) store.DocumentExecution {
	t.Helper()
	ctx := t.Context()
	enabled := e.Store.WithEmailRefinement()
	job, err := enabled.StartDocumentJob(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if ids, err := e.Store.QueuedDocumentIDs(ctx, 1); err != nil || len(ids) != 0 {
		t.Fatal("paused queue", ids, err)
	}
	if _, claimed, err := e.Store.ClaimDocument(ctx, job.JobID, e.Now); claimed || !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("paused claim", err)
	}
	exec, claimed, err := enabled.ClaimDocument(ctx, job.JobID, e.Now)
	if err != nil || !claimed || exec.Changed {
		t.Fatal("claim", err)
	}
	snapshot, err := enabled.DocumentProfileSnapshot(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	exec.SourceFingerprint = snapshot.Fingerprint
	return exec
}

func TestEmailRefinementFences(t *testing.T) {
	e, r := emailFixture(t)
	ctx := t.Context()
	s := e.Store.WithEmailRefinement()
	if !strings.HasPrefix(e.DatabaseURL(), "file:") {
		// An uncommitted legacy writer is invisible to a normal snapshot.
		// Refuse immediately instead of waiting on a stale snapshot.
		for _, table := range []string{`"Job"`, `"GmailReplyDelivery"`} {
			tx, err := e.DB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.ExecContext(ctx, `LOCK TABLE `+table+` IN ROW EXCLUSIVE MODE`); err != nil {
				_ = tx.Rollback()
				t.Fatal(err)
			}
			_, err = s.StartDocumentJob(ctx, r)
			if rollback := tx.Rollback(); rollback != nil {
				t.Fatal(rollback)
			}
			if !errors.Is(err, store.ErrConflict) {
				t.Fatal("missed concurrent writer", table, err)
			}
		}
	}
	change := func(raw string) { e.Exec(`UPDATE "Document" SET units=`+e.JSONPlaceholder()+` WHERE id='mail'`, raw) }
	delivery := func() {
		e.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash") VALUES (?,'test-mail')`, "application:"+auth.HashToken("app-empty"))
	}
	clearDelivery := func() { e.Exec(`DELETE FROM "GmailReplyDelivery" WHERE "bodyHash"='test-mail'`) }
	writer := func() {
		e.SeedJob(storetest.JobFixture{ID: "writing", Type: "write-email", Key: "legacy-email", ApplicationID: "app-empty", Status: "RUNNING", Input: `{}`})
	}
	clearWriter := func() { e.Exec(`DELETE FROM "Job" WHERE id='writing'`) }
	refuse := func() {
		t.Helper()
		if _, err := s.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrConflict) {
			t.Fatal("unsafe submission", err)
		}
	}
	writer()
	refuse()
	clearWriter()
	delivery()
	refuse()
	clearDelivery()
	e.Exec(`UPDATE "Application" SET frozen='{}' WHERE id='app-empty'`)
	refuse()
	e.Exec(`UPDATE "Application" SET frozen=NULL WHERE id='app-empty'`)
	change(strings.Replace(emailSource, `"unverified":[]`, `"unverified":[],"unknown":true`, 1))
	refuse()
	change(emailSource)
	exec := claimEmail(t, e, r)
	reserve := func(want error) {
		t.Helper()
		if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, want) {
			t.Fatal("reservation", err, "want", want)
		}
	}
	writer()
	reserve(store.ErrConflict)
	clearWriter()
	delivery()
	reserve(store.ErrConflict)
	clearDelivery()
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id='document-token'`)
	reserve(store.ErrUnauthorized)
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=false WHERE id='document-token'`)
	change(strings.Replace(emailSource, "First", "Revised", 1))
	reserve(store.ErrConflict)
	change(emailSource)
	reserve(nil)
	exec.ProviderStarted = true
	answer := store.DocumentAnswer{Reply: "Changed.", PromptVersion: "refine-chat@11", Edits: []store.DocumentEdit{
		{Document: domain.DocumentKindEmail, UnitID: "subject", PreviousText: "First", Text: "Second"},
	}}
	fail := func(want error) {
		t.Helper()
		if _, err := s.CompleteDocument(ctx, exec, answer, e.Now); !errors.Is(err, want) {
			t.Fatal("unsafe completion", err, "want", want)
		}
	}
	writer()
	fail(store.ErrConflict)
	clearWriter()
	delivery()
	fail(store.ErrConflict)
	clearDelivery()
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id='document-token'`)
	fail(store.ErrUnauthorized)
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=false WHERE id='document-token'`)
	for _, text := range []string{"Subject\r\nCc: someone", "Subject\u2028more", strings.Repeat("😀", 251)} {
		answer.Edits[0].Text = text
		fail(store.ErrValidation)
	}
	answer.Edits[0].Text = "Second"
	change(strings.Replace(emailSource, "one@example.invalid", "other@example.invalid", 1))
	fail(store.ErrConflict)
	change(strings.Replace(emailSource, `"unverified":[]`, `"unverified":["new note"]`, 1))
	out, err := s.CompleteDocument(ctx, exec, answer, e.Now)
	if err != nil || out.Edited != 0 {
		t.Fatal("concurrent verification lost", err)
	}
	doc, err := s.GetDocument(ctx, "app-empty", "profile-1", domain.DocumentKindEmail)
	if err != nil || doc.VersionCount != 0 || doc.Units[1].Text != "First" || (*doc.Units[1].Unverified)[0] != "new note" {
		t.Fatal("unexpected draft write", err)
	}
}

func TestEmailRefinementWebRecovery(t *testing.T) {
	e, r := emailFixture(t)
	ctx := t.Context()
	web := e.Store.WithWebDocumentAI("fixture-fingerprint")
	s := web.WithEmailRefinement()
	r.Now = time.Now().UTC()
	r.Scope.TokenID = "web_0123456789abcdef0123456789abcdef"
	if err := s.StartWebSession(ctx, r.Scope.TokenID, r.Now, r.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	job, err := s.StartDocumentJob(ctx, r)
	if err != nil || !strings.HasPrefix(job.JobID, "job_web_mail_") {
		t.Fatal("web start", err)
	}
	for _, paused := range []*store.Store{web, e.Store.WithEmailRefinement()} {
		if ids, err := paused.QueuedDocumentIDs(ctx, 1); err != nil || len(ids) > 0 {
			t.Fatal("disabled worker dispatch", ids, err)
		}
		if _, err := paused.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, r.Now); err == nil {
			t.Fatal("disabled lookup")
		}
	}
	exec, ok, err := s.ClaimDocument(ctx, job.JobID, r.Now)
	if err != nil || !ok {
		t.Fatal("web claim", err)
	}
	profile, err := s.DocumentProfileSnapshot(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	exec.SourceFingerprint = profile.Fingerprint
	if err := s.ReserveDocumentProvider(ctx, exec, r.Now); err != nil {
		t.Fatal(err)
	}
	for _, paused := range []*store.Store{web, e.Store.WithEmailRefinement()} {
		if err := paused.RecoverGoJobs(ctx, r.Now, false, true); err != nil {
			t.Fatal(err)
		}
		if status, err := s.DocumentAIStatus(ctx, exec.Scope, r.Now); err != nil || status != "RUNNING" {
			t.Fatal("paused recovery", status, err)
		}
	}
	if err := s.RecoverGoJobs(ctx, r.Now, false, true); err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, r.Now); err != nil || receipt.Status != "UNKNOWN" || receipt.JobID != job.JobID {
		t.Fatal("uncertain receipt", receipt, err)
	}
	r.IdempotencyKey = "different-key-12345678"
	if _, err := s.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrConflict) {
		t.Fatal("quarantined email resubmitted", err)
	}
}

func TestEmailRefinementUndo(t *testing.T) {
	e, r := emailFixture(t)
	ctx := t.Context()
	s := e.Store.WithEmailRefinement()
	body := strings.Repeat("a", 20000)
	e.Exec(`UPDATE "Document" SET units=`+e.JSONPlaceholder()+` WHERE id='mail'`, strings.Replace(emailSource, "Message", body, 1))
	exec := claimEmail(t, e, r)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); err != nil {
		t.Fatal(err)
	}
	exec.ProviderStarted = true
	answer := store.DocumentAnswer{Reply: "Revised.", PromptVersion: "refine-chat@11", Edits: []store.DocumentEdit{
		{Document: domain.DocumentKindEmail, UnitID: "subject", PreviousText: "First", Text: "Second"},
		{Document: domain.DocumentKindEmail, UnitID: "body", PreviousText: body, Text: "Short"},
	}}
	result, err := s.CompleteDocument(ctx, exec, answer, e.Now)
	if err != nil || result.Edited != 2 {
		t.Fatal("whole edit", err)
	}
	chat, err := s.DocumentMessages(ctx, r.Scope.TokenID, "profile-1", "app-empty", "", e.Now, true)
	if err != nil || len(chat.Items) != 2 || chat.Items[0].UndoRevision == "" {
		t.Fatal("undo missing", err)
	}
	undo := func() (bool, error) {
		return s.UndoMessage(ctx, r.Scope.TokenID, "profile-1", "app-empty", "undo-email-fixture-01", result.MessageID, chat.Items[0].UndoRevision, e.Now.Add(time.Second))
	}
	e.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-empty'`, e.Now)
	if _, err := undo(); !errors.Is(err, store.ErrConflict) {
		t.Fatal("undo after send", err)
	}
	e.Exec(`UPDATE "Application" SET "sentAt"=NULL WHERE id='app-empty'`)
	for _, want := range []bool{false, true} {
		if replay, err := undo(); err != nil || replay != want {
			t.Fatal("undo", err, replay)
		}
	}
	doc, err := s.GetDocument(ctx, "app-empty", "profile-1", domain.DocumentKindEmail)
	if err != nil || doc.VersionCount != 3 || doc.Units[1].Text != "First" || doc.Units[1].Unverified == nil || doc.Units[2].Text != body {
		t.Fatal("undo lost data", err)
	}
}
