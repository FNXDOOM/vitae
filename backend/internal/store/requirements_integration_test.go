//go:build integration

package store_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func TestRequirementsFences(t *testing.T) {
	e, r, _ := documentFixture(t, "app-sent")
	s := e.Store.WithRequirements(func(map[string]string) bool { return true })
	ctx := t.Context()
	r.Operation, r.Scope.Kind = string(store.CheckRequirements), store.RequirementsScope
	e.Exec(`UPDATE "Profile" SET "levelFrom"='mid',"levelTo"='senior',headline='Current profile' WHERE id='profile-1'`)
	e.Exec(`UPDATE "Application" SET "postingText"='Design tools',mode='Home office',"matchedWith"='previous',"match"=`+e.JSONPlaceholder()+` WHERE id='app-sent'`, `{"items":[{"requirement":"Previous","result":"gap","skill":null,"experienceIds":[],"note":null}]}`)
	if _, err := e.Store.StartDocumentJob(ctx, r); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("disabled", err)
	}
	if !strings.HasPrefix(e.DatabaseURL(), "file:") {
		tx, err := e.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `LOCK TABLE "Skill" IN ROW EXCLUSIVE MODE`); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		_, err = s.StartDocumentJob(ctx, r)
		if rollback := tx.Rollback(); rollback != nil {
			t.Fatal(rollback)
		}
		if !errors.Is(err, store.ErrConflict) {
			t.Fatal("profile writer", err)
		}
	}
	start, err := s.StartDocumentJob(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	paused := e.Store.WithRequirements(nil)
	if receipt, err := paused.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, e.Now); err != nil || receipt.Status != "QUEUED" {
		t.Fatal("paused lookup", err)
	}
	if ids, err := paused.QueuedDocumentIDs(ctx, 1); err != nil || len(ids) != 0 {
		t.Fatal("paused queue", err)
	}
	if _, ok, err := paused.ClaimDocument(ctx, start.JobID, e.Now); ok || !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("paused claim", err)
	}
	exec, ok, err := s.ClaimDocument(ctx, start.JobID, e.Now)
	if err != nil || !ok || exec.Changed || exec.Scoring.Posting.Remote == nil || !*exec.Scoring.Posting.Remote || !strings.Contains(string(exec.Scoring.Profile), "Current profile") {
		t.Fatal("claim", err)
	}
	e.Exec(`UPDATE "Profile" SET headline='Changed' WHERE id='profile-1'`)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("stale profile", err)
	}
	e.Exec(`UPDATE "Profile" SET headline='Current profile' WHERE id='profile-1'`)
	e.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES ('scorer','jev',?)`, e.Now)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("changed provider", err)
	}
	e.Exec(`DELETE FROM "Setting" WHERE key='scorer'`)
	if err := s.ReserveDocumentProvider(ctx, exec, e.Now); err != nil {
		t.Fatal(err)
	}
	exec.ProviderStarted = true
	answer := store.DocumentAnswer{PromptVersion: "score-posting@3"}
	for _, rows := range [][]store.RequirementAnswer{nil, {{Text: " "}}, {{Text: "Valid"}, {Text: ""}}, make([]store.RequirementAnswer, 101)} {
		answer.Requirements = rows
		if _, err := s.CompleteDocument(ctx, exec, answer, e.Now); !errors.Is(err, store.ErrValidation) {
			t.Fatal("invalid replacement", err)
		}
	}
	answer.Requirements = []store.RequirementAnswer{{Text: "Design tools", Covered: true}}
	e.Exec(`UPDATE "Application" SET "postingText"='New posting' WHERE id='app-sent'`)
	if _, err := s.CompleteDocument(ctx, exec, answer, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("changed posting", err)
	}
	if err := e.Store.RecoverGoJobs(ctx, e.Now, false, true); err != nil {
		t.Fatal(err)
	}
	if state, err := s.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, e.Now); err != nil || state.Status != "RUNNING" {
		t.Fatal("disabled recovery", err)
	}
	if err := s.RecoverGoJobs(ctx, e.Now, false, true); err != nil {
		t.Fatal(err)
	}
	if state, err := s.DocumentAIReceipt(ctx, r.Scope, r.IdempotencyKey, e.Now); err != nil || state.Status != "UNKNOWN" {
		t.Fatal("recovery", err)
	}
	a, err := s.Activity(ctx, "app-sent", "profile-1", e.Now, true, "")
	if err != nil || len(a.Match) != 1 || a.Match[0].Requirement != "Previous" || a.RequirementsCheck != "READY" {
		t.Fatal("lost previous match", err)
	}
}
