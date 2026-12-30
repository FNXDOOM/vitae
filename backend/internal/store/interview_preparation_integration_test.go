//go:build integration

package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func TestInterviewPreparationFences(t *testing.T) {
	e, r, _ := documentFixture(t, "app-empty")
	ctx := t.Context()
	s := e.Store.WithInterviewPreparation()
	r.Scope.Kind, r.Operation = store.InterviewScope, string(store.PrepareInterview)
	e.Exec(`UPDATE "Application" SET status='INTERVIEW' WHERE id='app-empty'`)
	e.Exec(`INSERT INTO "Interview" (id,"applicationId",round,place,people,minutes,notes,"updatedAt") VALUES ('round-a','app-empty',1,'Remote','Casey',45,'Notes',?)`, e.Now)
	r.Original = &store.DocumentOriginal{ID: "round-a", Revision: e.Now.Format(time.RFC3339Nano)}
	if _, err := e.Store.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("paused submission", err)
	}
	if !strings.HasPrefix(e.DatabaseURL(), "file:") {
		tx, err := e.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `LOCK TABLE "Interview" IN ROW EXCLUSIVE MODE`); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		_, err = s.StartDocumentJob(ctx, r)
		if rollback := tx.Rollback(); rollback != nil {
			t.Fatal(rollback)
		}
		if !errors.Is(err, store.ErrConflict) {
			t.Fatal("concurrent interview change", err)
		}
	}
	e.Exec(`INSERT INTO "Job" (id,type,"key","applicationId",input,status,"createdAt","updatedAt") VALUES ('legacy','prepare-interview','prepare:app-empty','app-empty','{}','RUNNING',?,?)`, e.Now, e.Now)
	if _, err := s.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrConflict) {
		t.Fatal("legacy writer", err)
	}
	e.Exec(`UPDATE "Job" SET status='DONE' WHERE id='legacy'`)
	job, err := s.StartDocumentJob(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	if ids, err := e.Store.QueuedDocumentIDs(ctx, 1); err != nil || len(ids) != 0 {
		t.Fatal("paused queue", err)
	}
	if _, ok, err := e.Store.ClaimDocument(ctx, job.JobID, e.Now); ok || !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("paused claim", err)
	}
	exec, ok, err := s.ClaimDocument(ctx, job.JobID, e.Now)
	if err != nil || !ok || exec.Changed || exec.Interview.People != "Casey" {
		t.Fatal("claim", err)
	}
	if err := e.Store.RecoverGoJobs(ctx, e.Now, false, true); err != nil {
		t.Fatal(err)
	}
	profile, err := s.DocumentProfileSnapshot(ctx, exec)
	if err != nil {
		t.Fatal(err)
	}
	exec.SourceFingerprint = profile.Fingerprint
	e.Exec(`UPDATE "Interview" SET notes='Concurrent change' WHERE id='round-a'`)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("changed notes", err)
	}
	e.Exec(`UPDATE "Interview" SET notes='Notes' WHERE id='round-a'`)
	e.Exec(`UPDATE "Interview" SET people='Changed' WHERE id='round-a'`)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("changed people", err)
	}
	e.Exec(`UPDATE "Interview" SET people='Casey' WHERE id='round-a'`)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); err != nil {
		t.Fatal(err)
	}
	exec.ProviderStarted = true
	answer := store.DocumentAnswer{Checklist: []domain.PrepItem{{Text: "Read"}}, PromptVersion: "prepare-interview@2"}
	if _, err := s.CompleteDocument(ctx, exec, store.DocumentAnswer{PromptVersion: answer.PromptVersion}, e.Now); !errors.Is(err, store.ErrValidation) {
		t.Fatal("empty reply", err)
	}
	e.Exec(`UPDATE "Interview" SET prep=`+e.JSONPlaceholder()+` WHERE id='round-a'`, `[{"text":"Existing","done":true}]`)
	if _, err := s.CompleteDocument(ctx, exec, answer, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("overwrote tick", err)
	}
	a, err := s.Activity(ctx, "app-empty", "profile-1", e.Now, true, "")
	if err != nil || len(a.Rounds) != 1 || len(a.Rounds[0].Prep) != 1 || !a.Rounds[0].Prep[0].Done {
		t.Fatal("lost tick", err)
	}
	if err := s.RecoverGoJobs(ctx, e.Now, false, true); err != nil {
		t.Fatal(err)
	}
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id='document-token'`)
	if status, err := s.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, e.Now); err != nil || status.Status != "UNKNOWN" {
		t.Fatal("uncertain provider result", err)
	}
	e.Exec(`UPDATE "PersonalToken" SET "readOnly"=false WHERE id='document-token'`)
	r.IdempotencyKey += "new"
	if _, err := s.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrConflict) {
		t.Fatal("replaced uncertain outcome", err)
	}
}
