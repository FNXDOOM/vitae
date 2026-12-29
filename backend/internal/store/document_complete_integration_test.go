//go:build integration

package store_test

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func startDocumentAt(t *testing.T, e *storetest.Env, request store.DocumentStartRequest, now time.Time) (store.DocumentStartResult, error) {
	t.Helper()
	request.Now = now
	return e.Store.StartDocumentJob(t.Context(), request)
}

func checkSendRevision(t *testing.T, e *storetest.Env, app string, draft bool) func() {
	t.Helper()
	if draft {
		e.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL WHERE id=?`, app)
	}
	before, err := e.Store.GetApplication(t.Context(), app, "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		after, err := e.Store.GetApplication(t.Context(), app, "profile-1")
		if err != nil || (draft && !after.UpdatedAt.After(before.UpdatedAt)) || (!draft && !after.UpdatedAt.Equal(before.UpdatedAt)) {
			t.Fatalf("unexpected application revision after generated content (draft %t): %v", draft, err)
		}
	}
}

func TestDocumentCommitCreatesHistoryResultAndTerminalAttempt(t *testing.T) {
	e, request, _ := documentFixture(t, "app-empty")
	check := checkSendRevision(t, e, "app-empty", true)
	started, err := startDocumentAt(t, e, request, e.Now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimDocument(t.Context(), started.JobID, e.Now.Add(time.Second))
	if err != nil || !claimed {
		t.Fatalf("claim = %v %v", claimed, err)
	}
	profile, err := e.Store.DocumentProfileSnapshot(t.Context(), execution)
	if err != nil {
		t.Fatal(err)
	}
	execution.SourceFingerprint = profile.Fingerprint
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	execution.ProviderStarted = true
	answer := store.DocumentAnswer{Units: []domain.DocumentUnit{{ID: "summary", Label: "Summary", Text: "Generated summary"}, {ID: "skills", Label: "Skills", Text: "Go · PostGIS"}}, ThemeID: "", PromptVersion: "tailor-resume@11+own"}
	outcome, err := e.Store.CompleteDocument(t.Context(), execution, answer, e.Now.Add(3*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	check()
	document, err := e.Store.GetDocument(t.Context(), "app-empty", "profile-1", domain.DocumentKindResume)
	if err != nil || document.ID != outcome.DocumentID || document.Units[0].Text != "Generated summary" || *document.WrittenWith != answer.PromptVersion {
		t.Fatalf("saved document = %+v %v", document, err)
	}
	versions, err := e.Store.ListDocumentVersions(t.Context(), "app-empty", "profile-1", domain.DocumentKindResume)
	if err != nil || len(versions) != 1 || versions[0].Cause != domain.VersionCauseWritten {
		t.Fatalf("history = %+v %v", versions, err)
	}
	scope := request.Scope
	scope.JobID = started.JobID
	status, err := e.Store.DocumentAIStatus(t.Context(), scope, e.Now.Add(3*time.Second))
	if err != nil || status != "DONE" {
		t.Fatalf("status = %q %v", status, err)
	}
	if _, err := e.Store.CompleteDocument(t.Context(), execution, answer, e.Now.Add(4*time.Second)); err == nil {
		t.Fatal("duplicate provider completion was accepted")
	}
}

func TestDocumentRefineNoOpPreservesVerification(t *testing.T) {
	e, request, doc := documentFixture(t, "app-sent")
	request.Operation = "refine"
	request.Request = "Review the summary"
	request.Original = &store.DocumentOriginal{ID: doc.ID, Revision: doc.UpdatedAt.UTC().Format(time.RFC3339Nano)}
	start, err := e.Store.StartDocumentJob(t.Context(), request)
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimDocument(t.Context(), start.JobID, e.Now)
	if err != nil || !claimed {
		t.Fatal("claim", err)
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
	answer := store.DocumentAnswer{Reply: "Reviewed.", PromptVersion: "refine-chat@11", Edits: []store.DocumentEdit{
		{Document: domain.DocumentKindResume, UnitID: doc.Units[0].ID, PreviousText: doc.Units[0].Text, Text: doc.Units[0].Text},
		{Document: domain.DocumentKindResume, UnitID: doc.Units[1].ID, PreviousText: doc.Units[1].Text, Text: " \t "},
	}}
	outcome, err := e.Store.CompleteDocument(t.Context(), execution, answer, e.Now)
	if err != nil || outcome.Edited != 0 || outcome.MessageID == "" {
		t.Fatal("unexpected changes", outcome, err)
	}
	after, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || !reflect.DeepEqual(doc, after) {
		t.Fatal("no-op changed saved document", err)
	}
	messages, err := e.Store.DocumentMessages(t.Context(), "document-token", "profile-1", "app-sent", "", e.Now, true)
	if err != nil || len(messages.Items) != 2 || messages.Items[0].UndoRevision != "" {
		t.Fatal("unexpected undo for unchanged units", err)
	}
}

func TestDocumentRefinePreservesUndoAndStaleInputFence(t *testing.T) {
	t.Run("sent", func(t *testing.T) { checkRefine(t, false) })
	t.Run("draft", func(t *testing.T) { checkRefine(t, true) })
}

func checkRefine(t *testing.T, draft bool) {
	e, request, doc := documentFixture(t, "app-sent")
	e.Exec(`UPDATE "DocumentVersion" SET "createdAt"=? WHERE id='ver-new'`, e.Now.Add(time.Hour))
	check := checkSendRevision(t, e, "app-sent", draft)
	request.Operation = "refine"
	request.Original = &store.DocumentOriginal{ID: doc.ID, Revision: doc.UpdatedAt.UTC().Format(time.RFC3339Nano)}
	request.Request = "Improve the summary"
	started, err := startDocumentAt(t, e, request, e.Now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimDocument(t.Context(), started.JobID, e.Now.Add(time.Second))
	if err != nil || !claimed {
		t.Fatalf("claim = %v %v", claimed, err)
	}
	profile, err := e.Store.DocumentProfileSnapshot(t.Context(), execution)
	if err != nil {
		t.Fatal(err)
	}
	execution.SourceFingerprint = profile.Fingerprint
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	execution.ProviderStarted = true
	old := doc.Units[0].Text
	historyBefore, err := e.Store.ListDocumentVersions(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := e.Store.CompleteDocument(t.Context(), execution, store.DocumentAnswer{Reply: "Changed as requested.", Edits: []store.DocumentEdit{{Document: domain.DocumentKindResume, UnitID: "summary", Text: "Refined summary", PreviousText: old}}, PromptVersion: "refine-chat@7+own"}, e.Now.Add(3*time.Second))
	if err != nil || outcome.MessageID == "" || outcome.Edited != 1 {
		t.Fatalf("result = %+v %v", outcome, err)
	}
	check()
	changed, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || changed.Units[0].Text != "Refined summary" {
		t.Fatalf("saved refinement = %+v %v", changed, err)
	}
	var edits string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT edits FROM "ChatMessage" WHERE id=?`), outcome.MessageID).Scan(&edits); err != nil {
		t.Fatal(err)
	}
	var undo []store.DocumentEdit
	if err := json.Unmarshal([]byte(edits), &undo); err != nil {
		t.Fatal(err)
	}
	if undo[0].PreviousText != old {
		t.Fatalf("undo text changed: %+v", undo)
	}
	historyAfter, err := e.Store.ListDocumentVersions(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || len(historyAfter) != len(historyBefore)+1 || historyAfter[0].Cause != domain.VersionCauseRefined || !historyAfter[0].CreatedAt.After(historyBefore[0].CreatedAt) {
		t.Fatalf("history before=%d after=%d err=%v", len(historyBefore), len(historyAfter), err)
	}
	// After a late commit, its attempt is terminal; another completion cannot
	// overwrite it, and a stale request does not expose job result content.
	if _, err := e.Store.CompleteDocument(t.Context(), execution, store.DocumentAnswer{Reply: "late", PromptVersion: "late"}, e.Now.Add(4*time.Second)); err == nil {
		t.Fatal("stale completion was accepted")
	}
	messages, err := e.Store.DocumentMessages(t.Context(), "document-token", "profile-1", "app-sent", "", e.Now.Add(5*time.Second), true)
	if err != nil || len(messages.Items) != 2 || messages.Items[0].UndoRevision == "" || messages.Items[0].ID != outcome.MessageID {
		t.Fatal("missing undo for committed refinement", err)
	}
	if _, err := e.Store.UndoMessage(t.Context(), "document-token", "profile-1", "app-sent", "undo-real-refinement", outcome.MessageID, messages.Items[0].UndoRevision, e.Now.Add(6*time.Second)); err != nil {
		t.Fatal(err)
	}
	restored, err := e.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || !reflect.DeepEqual(restored.Units, doc.Units) || !reflect.DeepEqual(restored.Trimmed, doc.Trimmed) {
		t.Fatal("reply undo lost verification notes, line mappings or omissions", err)
	}
}

func TestDocumentSourceChangesInvalidateFinalSave(t *testing.T) {
	e, request, _ := documentFixture(t, "app-empty")
	started, err := startDocumentAt(t, e, request, e.Now.Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimDocument(t.Context(), started.JobID, e.Now.Add(time.Second))
	if err != nil || !claimed {
		t.Fatal("claim failed")
	}
	profile, err := e.Store.DocumentProfileSnapshot(t.Context(), execution)
	if err != nil {
		t.Fatal(err)
	}
	execution.SourceFingerprint = profile.Fingerprint
	if err := e.Store.ReserveDocumentProvider(t.Context(), execution, e.Now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	execution.ProviderStarted = true
	e.Exec(`INSERT INTO "Fact" (id,"applicationId",text,sort,"updatedAt") VALUES ('late-fact','app-empty','late fact',99,?)`, e.Now.Add(time.Second))
	storedAnswer := store.DocumentAnswer{Units: []domain.DocumentUnit{{ID: "summary", Label: "Summary", Text: "Should not overwrite"}}, PromptVersion: "tailor-resume@11"}
	if _, err := e.Store.CompleteDocument(t.Context(), execution, storedAnswer, e.Now.Add(time.Second)); err == nil {
		t.Fatal("changed effective input accepted")
	}
	if _, err := e.Store.GetDocument(t.Context(), "app-empty", "profile-1", domain.DocumentKindResume); err == nil {
		t.Fatal("invalidated output created a document")
	}
	var jobStatus string
	if err := e.DB.QueryRow(unitSQLParam(`SELECT status FROM "Job" WHERE id=?`), started.JobID).Scan(&jobStatus); err != nil || jobStatus != "RUNNING" {
		t.Fatalf("partial job completion: %q %v", jobStatus, err)
	}
}
