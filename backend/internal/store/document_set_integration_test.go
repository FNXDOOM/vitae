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

func TestDocumentSetFences(t *testing.T) {
	e, r := emailFixture(t)
	ctx := t.Context()
	paused := e.Store.WithEmailRefinement()
	s := paused.WithDocumentSetRefinement()
	const cv = `[{"id":"summary","label":"Summary","text":"First","unverified":[]}]`
	e.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES ('cv','app-empty','RESUME',`+e.JSONPlaceholder()+`,?)`, cv, r.Original.Revision)
	r.Scope.Kind = store.DocumentSetScope
	r.Originals = store.DocumentSet{domain.DocumentKindEmail: *r.Original, domain.DocumentKindResume: {ID: "cv", Revision: r.Original.Revision}}
	r.Original = nil
	r.Operation = "refineSet"
	delivery := func() {
		e.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash") VALUES (?,'set-test')`, "application:"+auth.HashToken("app-empty"))
	}
	clearDelivery := func() { e.Exec(`DELETE FROM "GmailReplyDelivery" WHERE "bodyHash"='set-test'`) }
	delivery()
	if _, err := s.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrConflict) {
		t.Fatal("accepted during delivery", err)
	}
	clearDelivery()
	if !strings.HasPrefix(e.DatabaseURL(), "file:") {
		for _, table := range []string{`"Document"`, `"DocumentVersion"`, `"ChatMessage"`} {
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
	if _, err := paused.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("paused start", err)
	}
	job, err := s.StartDocumentJob(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if ids, err := paused.QueuedDocumentIDs(ctx, 1); err != nil || len(ids) != 0 {
		t.Fatal("paused queue", err)
	}
	if _, ok, err := paused.ClaimDocument(ctx, job.JobID, e.Now); ok || !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("paused claim", err)
	}
	exec, ok, err := s.ClaimDocument(ctx, job.JobID, e.Now)
	if err != nil || !ok || exec.Changed {
		t.Fatal("claim", err)
	}
	profile, err := s.DocumentProfileSnapshot(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	exec.SourceFingerprint = profile.Fingerprint
	delivery()
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("dispatched during delivery", err)
	}
	clearDelivery()
	change := func(raw string) { e.Exec(`UPDATE "Document" SET units=`+e.JSONPlaceholder()+` WHERE id='cv'`, raw) }
	change(strings.Replace(cv, `[]`, `["added"]`, 1))
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("sent changed notes", err)
	}
	change(cv)
	e.Exec(`UPDATE "ChatMessage" SET text='different' WHERE id=?`, exec.MessageID)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("sent changed instructions", err)
	}
	e.Exec(`UPDATE "ChatMessage" SET text=? WHERE id=?`, exec.Request, exec.MessageID)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); err != nil {
		t.Fatal(err)
	}
	exec.ProviderStarted = true
	answer := store.DocumentAnswer{Reply: "Done", PromptVersion: "refine-chat@11", Edits: []store.DocumentEdit{
		{Document: domain.DocumentKindResume, UnitID: "summary", PreviousText: "First", Text: "Revised"},
		{Document: domain.DocumentKindEmail, UnitID: "body", PreviousText: "Message", Text: "New body"},
	}}
	check := func(want error) {
		t.Helper()
		if _, err := s.CompleteDocument(ctx, exec, answer, e.Now); !errors.Is(err, want) {
			t.Fatal("completion", err, "want", want)
		}
		var intact bool
		if err := e.DB.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM "DocumentVersion" WHERE "documentId" IN ('cv','mail'))
			AND NOT EXISTS(SELECT 1 FROM "ChatMessage" WHERE "applicationId"='app-empty' AND role='AI')`).Scan(&intact); err != nil || !intact {
			t.Fatal("partial save", err)
		}
	}
	answer.Edits[1].Document = domain.DocumentKindCoverLetter
	check(store.ErrValidation)
	answer.Edits[1].Document = domain.DocumentKindEmail
	answer.Edits[1].UnitID = "to"
	check(store.ErrValidation)
	answer.Edits[1].UnitID = "body"
	answer.Edits[1].PreviousText = "wrong"
	check(store.ErrConflict)
	answer.Edits[1].PreviousText = "Message"
	delivery()
	check(store.ErrConflict)
	clearDelivery()
	change(strings.Replace(cv, "First", "New wording", 1))
	check(store.ErrConflict)
	change(cv)
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id='document-token'`)
	check(store.ErrUnauthorized)
	if err := paused.RecoverGoJobs(ctx, e.Now, false, true); err != nil {
		t.Fatal(err)
	}
	if status, err := s.DocumentAIStatus(ctx, exec.Scope, e.Now); err != nil || status != "RUNNING" {
		t.Fatal("disabled recovery", status, err)
	}
	if err := s.RecoverGoJobs(ctx, e.Now.Add(time.Minute), false, true); err != nil {
		t.Fatal(err)
	}
	if receipt, err := s.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, e.Now); err != nil || receipt.Status != "UNKNOWN" {
		t.Fatal("lost uncertain receipt", receipt, err)
	}
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=false WHERE id='document-token'`)
	check(store.ErrConflict)
	r.IdempotencyKey = "another-set-key-123456"
	if _, err := s.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrConflict) {
		t.Fatal("resubmission", err)
	}
}
