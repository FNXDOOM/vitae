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

func TestRefinePromptBoundToClaimedDocument(t *testing.T) {
	e, request, doc := documentFixture(t, "app-sent")
	request.Operation, request.Request = "refine", "Shorten the summary"
	request.Original = &store.DocumentOriginal{ID: doc.ID, Revision: doc.UpdatedAt.UTC().Format(time.RFC3339Nano)}
	started, err := e.Store.StartDocumentJob(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimDocument(t.Context(), started.JobID, e.Now)
	if err != nil || !claimed {
		t.Fatal("claim", err)
	}
	e.Exec(`INSERT INTO "Fact" (id,"applicationId",text,sort,"updatedAt") VALUES ('changed','app-sent','Updated facts',1,?)`, e.Now)
	if _, err := e.Store.DocumentProfileSnapshot(t.Context(), execution); !errors.Is(err, store.ErrConflict) {
		t.Fatal("prepared a prompt with stale application facts", err)
	}
	e.Exec(`DELETE FROM "Fact" WHERE id='changed'`)
	profile, err := e.Store.DocumentProfileSnapshot(t.Context(), execution)
	if err != nil {
		t.Fatal(err)
	}
	execution.SourceFingerprint = profile.Fingerprint
	e.Exec(`UPDATE "Document" SET units=`+e.JSONPlaceholder()+` WHERE id='doc-resume'`, `[{"id":"summary","label":"Summary","text":"New private wording"}]`)
	units, _, err := e.Store.RefinementUnits(t.Context(), execution)
	if err != nil || len(units) != 2 || units[0].Text != "Current summary" {
		t.Fatal("prompt read unapproved text after claim", err)
	}
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("changed source dispatched", err)
	}
}

func TestRefineTargetFencedAtReservationAndSave(t *testing.T) {
	e, request, doc := documentFixture(t, "app-sent")
	request.Operation, request.Request, request.TargetUnitID = "refine", "Shorten the summary", "summary"
	request.Original = &store.DocumentOriginal{ID: doc.ID, Revision: doc.UpdatedAt.UTC().Format(time.RFC3339Nano)}
	started, err := e.Store.StartDocumentJob(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimDocument(t.Context(), started.JobID, e.Now)
	if err != nil || !claimed {
		t.Fatal("claim", err)
	}
	profile, err := e.Store.DocumentProfileSnapshot(t.Context(), execution)
	if err != nil {
		t.Fatal(err)
	}
	execution.SourceFingerprint = profile.Fingerprint
	e.Exec(`UPDATE "ChatMessage" SET "targetUnit"='Role' WHERE role='USER' AND "applicationId"='app-sent'`)
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("changed target label dispatched", err)
	}
	e.Exec(`UPDATE "ChatMessage" SET "targetUnit"='Summary' WHERE role='USER' AND "applicationId"='app-sent'`)
	var input string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT input FROM "Job" WHERE id=?`), started.JobID).Scan(&input); err != nil {
		t.Fatal(err)
	}
	e.Exec(`UPDATE "Job" SET input=`+e.JSONPlaceholder()+` WHERE id=?`, strings.ReplaceAll(input, `"summary"`, `"experience:1"`), started.JobID)
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("changed target dispatched", err)
	}
	e.Exec(`UPDATE "Job" SET input=`+e.JSONPlaceholder()+` WHERE id=?`, input, started.JobID)
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now); err != nil {
		t.Fatal(err)
	}
	execution.ProviderStarted = true
	answer := store.DocumentAnswer{Reply: "Done", PromptVersion: "fixture", Edits: []store.DocumentEdit{{Document: domain.DocumentKindResume, UnitID: "experience:1", PreviousText: "Led Go projects", Text: "Unexpected replacement"}}}
	if _, err := e.Store.CompleteDocument(t.Context(), execution, answer, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("unselected change committed", err)
	}
	answer.Edits[0].UnitID = "summary"
	answer.Edits[0].PreviousText = "Current summary"
	e.Exec(`UPDATE "ChatMessage" SET "targetUnit"='Role' WHERE role='USER' AND "applicationId"='app-sent'`)
	if _, err := e.Store.CompleteDocument(t.Context(), execution, answer, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("changed target label committed", err)
	}
}

func TestRefinePreservesTextChangedBeforeFinalUnitCheck(t *testing.T) {
	e, request, doc := documentFixture(t, "app-sent")
	request.Operation = "refine"
	request.Now = e.Now.Add(-time.Hour)
	request.Request = "Rewrite the summary"
	request.Original = &store.DocumentOriginal{ID: doc.ID, Revision: doc.UpdatedAt.UTC().Format(time.RFC3339Nano)}
	started, err := e.Store.StartDocumentJob(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimDocument(t.Context(), started.JobID, e.Now)
	if err != nil || !claimed {
		t.Fatalf("claim = %v %v", claimed, err)
	}
	profile, err := e.Store.DocumentProfileSnapshot(t.Context(), execution)
	if err != nil {
		t.Fatal(err)
	}
	execution.SourceFingerprint = profile.Fingerprint
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now); err != nil {
		t.Fatal(err)
	}
	execution.ProviderStarted = true
	e.Exec(`UPDATE "Document" SET units='[{"id":"summary","label":"Summary","text":"The user edit"},{"id":"experience:1","label":"Role","text":"Led Go projects"}]' WHERE id='doc-resume'`)
	result, err := e.Store.CompleteDocument(t.Context(), execution, store.DocumentAnswer{Reply: "I could rewrite it.", Edits: []store.DocumentEdit{{Document: domain.DocumentKindResume, UnitID: "summary", Text: "Late generated text", PreviousText: "Current summary"}}, PromptVersion: "refine-chat@11"}, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || saved.Units[0].Text != "The user edit" {
		t.Fatalf("user edit overwritten: %+v %v", saved, err)
	}
	if result.Edited != 0 {
		t.Fatalf("stale edit applied: %+v", result)
	}
	var reply string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT text FROM "ChatMessage" WHERE id=?`), result.MessageID).Scan(&reply); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(reply, "I left the summary as it is: it changed while I was working.") {
		t.Fatalf("missing concurrency note: %s", reply)
	}
}
