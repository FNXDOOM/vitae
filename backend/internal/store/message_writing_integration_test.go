//go:build integration

package store_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func TestMessageWritingQueuedInputs(t *testing.T) {
	e, r, _ := documentFixture(t, "app-sent")
	s := e.Store.WithMessageWriting()
	r.Operation, r.Scope.Kind, r.Message = string(store.WriteMessage), store.MessageScope, &store.MessageCommand{Kind: "follow-up"}
	start, err := s.StartDocumentJob(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	e.Exec(`UPDATE "Profile" SET headline='Changed while queued' WHERE id='profile-1'`)
	exec, ok, err := s.ClaimDocument(t.Context(), start.JobID, e.Now)
	if err != nil || !ok || !exec.Changed {
		t.Fatal("queued draft accepted changed profile", err)
	}
}

func TestMessageWritingFences(t *testing.T) {
	e, r, _ := documentFixture(t, "app-sent")
	ctx := t.Context()
	s := e.Store.WithMessageWriting()
	r.Operation, r.Scope.Kind, r.Message = string(store.WriteMessage), store.MessageScope, &store.MessageCommand{Kind: "decline"}
	e.Exec(`UPDATE "Application" SET status='OFFER' WHERE id='app-sent'`)
	e.Exec(`INSERT INTO "Offer" (id,"applicationId",salary,holidays,office,"createdAt","updatedAt") VALUES ('offer','app-sent','100','','',?,?)`, e.Now, e.Now)
	if _, err := e.Store.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("disabled", err)
	}
	if !strings.HasPrefix(e.DatabaseURL(), "file:") {
		tx, err := e.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `LOCK TABLE "Offer" IN ROW EXCLUSIVE MODE`); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		_, err = s.StartDocumentJob(ctx, r)
		if rollback := tx.Rollback(); rollback != nil {
			t.Fatal(rollback)
		}
		if !errors.Is(err, store.ErrConflict) {
			t.Fatal("concurrent offer writer", err)
		}
	}
	e.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash") VALUES (?,'message')`, "follow-up:"+auth.HashToken("app-sent"))
	if _, err := s.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrConflict) {
		t.Fatal("delivery", err)
	}
	e.Exec(`UPDATE "GmailReplyDelivery" SET "sentId"='confirmed' WHERE "bodyHash"='message'`)
	start, err := s.StartDocumentJob(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	var raw []byte
	var legacy struct{ ApplicationID, Kind string }
	if err := e.DB.QueryRow(`SELECT input FROM "Job" WHERE type='write-message' AND "key"='message:app-sent'`).Scan(&raw); err != nil || json.Unmarshal(raw, &legacy) != nil || legacy.ApplicationID != "app-sent" || legacy.Kind != "decline" {
		t.Fatal("legacy message input", err)
	}
	if ids, err := e.Store.QueuedDocumentIDs(ctx, 1); err != nil || len(ids) != 0 {
		t.Fatal("disabled queue", err)
	}
	if _, ok, err := e.Store.ClaimDocument(ctx, start.JobID, e.Now); ok || !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("disabled claim", err)
	}
	exec, ok, err := s.ClaimDocument(ctx, start.JobID, e.Now)
	if err != nil || !ok || exec.Changed || exec.Message.Salary != "100" {
		t.Fatal("claim", err)
	}
	snapshot, err := s.DocumentProfileSnapshot(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	exec.SourceFingerprint = snapshot.Fingerprint
	e.Exec(`UPDATE "Offer" SET salary='200' WHERE id='offer'`)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("salary", err)
	}
	e.Exec(`UPDATE "Offer" SET salary='100' WHERE id='offer'`)
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id='document-token'`)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); err == nil {
		t.Fatal("read-only dispatch")
	}
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=false WHERE id='document-token'`)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); err != nil {
		t.Fatal(err)
	}
	exec.ProviderStarted = true
	answer := store.DocumentAnswer{PromptVersion: "write-message@2", Subject: "Hello\nBcc:", Body: "Example"}
	if _, err := s.CompleteDocument(ctx, exec, answer, e.Now); !errors.Is(err, store.ErrValidation) {
		t.Fatal("invalid subject", err)
	}
	answer.Subject = "Hello"
	e.Exec(`UPDATE "Document" SET units=`+e.JSONPlaceholder()+` WHERE id='doc-email'`, `[{"id":"to","label":"To","text":"other@example.invalid"}]`)
	if _, err := s.CompleteDocument(ctx, exec, answer, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("recipient changed", err)
	}
	if err := e.Store.RecoverGoJobs(ctx, e.Now, false, true); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, e.Now); err != nil || pending.Status != "RUNNING" {
		t.Fatal("paused recovery", err)
	}
	if err := s.RecoverGoJobs(ctx, e.Now, false, true); err != nil {
		t.Fatal(err)
	}
	if pending, err := s.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, e.Now); err != nil || pending.Status != "UNKNOWN" {
		t.Fatal("unknown", err)
	}
	if saved, err := s.ApplicationMessage(ctx, r.Scope.TokenID, r.Scope.ProfileID, r.Scope.ApplicationID, e.Now); err != nil || saved.Draft != nil {
		t.Fatal("unexpected write", err)
	}
}
