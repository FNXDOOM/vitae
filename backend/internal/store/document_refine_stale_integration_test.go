//go:build integration

package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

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
