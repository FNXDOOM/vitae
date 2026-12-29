//go:build integration

package api

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const resumeChanges = "/api/mobile/v1/applications/app-sent/documents/RESUME/changes?profileId=profile-1"

func resumeState(t *testing.T, e *testAPI) (domain.Document, []domain.DocumentVersion, map[string]any) {
	t.Helper()
	db := e.database.Store
	app, err := db.GetApplication(t.Context(), "app-sent", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := db.GetDocument(t.Context(), app.ID, "profile-1", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	history, err := db.ListDocumentVersions(t.Context(), app.ID, "profile-1", doc.Kind)
	if err != nil {
		t.Fatal(err)
	}
	var latest *string
	if len(history) > 0 {
		latest = &history[0].ID
	}
	return doc, history, map[string]any{"documentId": doc.ID, "expectedApplicationRevision": app.UpdatedAt,
		"expectedDocumentRevision": doc.UpdatedAt, "expectedLatestVersionId": latest}
}

func postResume(t *testing.T, e *testAPI, token, key string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	h := bearer(token)
	h["Idempotency-Key"] = key
	return e.request(t, "POST", resumeChanges, body, h)
}

func TestStandaloneDocumentBoundaries(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	writer, reader := e.issueToken(t, false), e.issueToken(t, true)
	before, versions, body := resumeState(t, e)
	const key = "standalone-test-edit"
	change := map[string]string{"operation": "edit", "unitId": "experience:1", "expected": "Led Go projects", "text": " • One\n\n 2) Two \n- "}
	body["change"] = change
	check := func(token string, want int) {
		t.Helper()
		r := postResume(t, e, token, key, body)
		if r.Code != want {
			t.Fatalf("status %d, want %d: %s", r.Code, want, r.Body)
		}
	}
	check(writer, 404)
	e.server.config.GoDocumentWrites = true
	check(reader, 403)
	body["change"] = map[string]string{"operation": "restore", "versionId": "ver-other"}
	check(writer, 404)
	body["change"] = change
	change["expected"] = "stale"
	check(writer, 409)
	change["expected"] = "Led Go projects"
	body["expectedLatestVersionId"] = nil
	check(writer, 409)
	body["expectedLatestVersionId"] = versions[0].ID
	body["expectedApplicationRevision"] = db.Now
	check(writer, 409)
	_, _, body = resumeState(t, e)
	body["change"] = change
	h := bearer(writer)
	h["Idempotency-Key"] = key
	if r := e.request(t, "POST", strings.Replace(resumeChanges, "profile-1", "profile-2", 1), body, h); r.Code != 404 {
		t.Fatalf("wrong profile: %d", r.Code)
	}
	db.Exec(`INSERT INTO "MobileRegenerationAttempt" ("jobId","applicationId",kind,"unitId","attemptRevision",phase,"providerStarted","createdAt")
		VALUES ('active','app-sent','DOCUMENT_AI','application',1,'QUEUED',false,'fixture')`)
	check(writer, 409)
	after, history, _ := resumeState(t, e)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(versions, history) {
		t.Fatal("refused write changed document or history")
	}
	db.Exec(`UPDATE "MobileRegenerationAttempt" SET phase='SUCCEEDED'`)
	check(writer, 200)
	after, history, _ = resumeState(t, e)
	if after.Units[1].Text != "One\nTwo" || !reflect.DeepEqual(after.Units[0], before.Units[0]) || len(history) != 4 || history[0].Detail != "Edited the Role" ||
		!history[0].CreatedAt.After(history[1].CreatedAt) || !reflect.DeepEqual(after.WrittenWith, before.WrittenWith) {
		t.Fatal("incorrect edit or history")
	}
	db.Exec(`UPDATE "MobileRegenerationAttempt" SET phase='QUARANTINED'`)
	if r := postResume(t, e, writer, key, body); r.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("lost reply not replayed")
	}
	check(e.issueToken(t, false), 409)
	db.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-sent'`)
	check(writer, 404)
	db.Exec(`UPDATE "Application" SET "awaitingReview"=false,"archivedAt"=? WHERE id='app-sent'`, db.Now.Format(time.RFC3339))
	check(writer, 404)
}

func TestStandaloneDocumentConcurrent(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	e.server.config.GoDocumentWrites = true
	token := e.issueToken(t, false)
	for _, same := range []bool{true, false} {
		before, _, body := resumeState(t, e)
		body["change"] = map[string]string{"operation": "edit", "unitId": "summary", "expected": before.Units[0].Text, "text": fmt.Sprintf("New %t", same)}
		start := make(chan struct{})
		results := make(chan *httptest.ResponseRecorder, 2)
		for i := range 2 {
			key := fmt.Sprintf("concurrent-document-%t-%d", same, i)
			if same {
				key = "concurrent-document-shared"
			}
			go func() { <-start; results <- postResume(t, e, token, key, body) }()
		}
		close(start)
		var applied, conflicts, replays int
		for range 2 {
			r := <-results
			switch {
			case r.Code == 409:
				conflicts++
			case r.Code == 200 && r.Header().Get("Idempotency-Replayed") == "true":
				replays++
			case r.Code == 200:
				applied++
			default:
				t.Errorf("concurrent response %d: %s", r.Code, r.Body)
			}
		}
		if applied != 1 || (same && replays != 1) || (!same && conflicts != 1) {
			t.Fatalf("applied=%d conflicts=%d replays=%d", applied, conflicts, replays)
		}
		doc, _, _ := resumeState(t, e)
		if !doc.UpdatedAt.After(before.UpdatedAt) || doc.Units[0].Unverified != nil || doc.Units[0].Serves == nil {
			t.Fatal("edit failed to advance revision or preserve requirements")
		}
	}
}

func TestStandaloneDocumentNoOp(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.GoDocumentWrites = true
	db := e.database
	db.SeedDocuments()
	token := e.issueToken(t, false)
	before, versions, body := resumeState(t, e)
	change := map[string]string{"operation": "edit", "unitId": "experience:1", "expected": "Led Go projects", "text": "\ufeff•\u00a0Led Go projects \r\n"}
	body["change"] = change
	const key = "standalone-no-op-edit"
	for i := range 2 {
		r := postResume(t, e, token, key, body)
		if r.Code != 200 || (r.Header().Get("Idempotency-Replayed") == "true") != (i == 1) {
			t.Fatalf("no-op %d: %d", i, r.Code)
		}
	}
	after, history, _ := resumeState(t, e)
	if !reflect.DeepEqual(before, after) || !reflect.DeepEqual(versions, history) {
		t.Fatal("no-op advanced document history")
	}
	change["text"] = "Other"
	if r := postResume(t, e, token, key, body); r.Code != 409 {
		t.Fatal("no-op did not bind the original request")
	}
	change["text"] = "\ufeff•\u00a0Led Go projects \r\n"
	db.Exec(`UPDATE "PersonalToken" SET "expiresAt"=?`, db.Now.Add(-time.Hour).Format(time.RFC3339))
	if r := postResume(t, e, token, key, body); r.Code != 401 {
		t.Fatal("expired token replayed receipt")
	}
	db.Exec(`DELETE FROM "PersonalToken"`)
	if r := postResume(t, e, token, key, body); r.Code != 401 {
		t.Fatal("revoked token replayed receipt")
	}
}

func TestStandaloneDocumentRestoreState(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.GoDocumentWrites = true
	db := e.database
	db.SeedDocuments()
	writer := e.issueToken(t, false)
	j := db.JSONPlaceholder()
	db.Exec(`UPDATE "Application" SET sections=`+j+`,frozen=`+j+` WHERE id='app-sent'`,
		`{"order":["skills"],"skillsOf":{"experience:1":["go"]},"links":"ADDRESS","future":{"retain":true}}`,
		`{"profile":{"basics":{"name":"Present"}},"paper":"LETTER","themes":{},"dateFormat":"NUMERIC"}`)
	db.Exec(`UPDATE "DocumentVersion" SET state=`+j+` WHERE id='ver-new'`, `{"copyBefore":{"own":true,"profile":false}}`)
	db.Exec(`UPDATE "DocumentVersion" SET state=`+j+` WHERE id='ver-old'`, `{"skillsOf":null,"trimmed":null}`)
	before, original, body := resumeState(t, e)
	body["change"] = map[string]string{"operation": "restore", "versionId": "ver-old"}
	const key = "standalone-restore-1"
	if r := postResume(t, e, writer, key, body); r.Code != 409 {
		t.Fatalf("malformed saved profile: %d", r.Code)
	}
	doc, history, _ := resumeState(t, e)
	if !reflect.DeepEqual(doc, before) || !reflect.DeepEqual(original, history) {
		t.Fatal("incomplete rollback after invalid profile")
	}
	db.Exec(`UPDATE "DocumentVersion" SET state=`+j+` WHERE id='ver-new'`, `{"copyBefore":{"own":true,"profile":{"basics":{"name":"Original"}}}}`)
	if r := postResume(t, e, writer, key, body); r.Code != 200 {
		t.Fatalf("restore: %d %s", r.Code, r.Body)
	}
	checkApp := func(name string, skills bool) {
		t.Helper()
		var sections, frozen []byte
		if err := db.DB.QueryRow(`SELECT sections,frozen FROM "Application" WHERE id='app-sent'`).Scan(&sections, &frozen); err != nil {
			t.Fatal(err)
		}
		var copy struct {
			Profile           struct{ Basics struct{ Name string } }
			Paper, DateFormat string
		}
		var layout struct {
			SkillsOf map[string][]string
			Links    string
			Future   struct{ Retain bool }
		}
		if json.Unmarshal(frozen, &copy) != nil || copy.Profile.Basics.Name != name || copy.Paper != "LETTER" || copy.DateFormat != "NUMERIC" ||
			json.Unmarshal(sections, &layout) != nil || layout.Links != "ADDRESS" || !layout.Future.Retain || (len(layout.SkillsOf) > 0) != skills {
			t.Fatal("wrong profile copy, skills or sent settings")
		}
	}
	checkApp("Original", false)
	doc, history, next := resumeState(t, e)
	if len(history) != 4 || history[1].Cause != domain.VersionCauseBeforeRestore || history[0].Cause != domain.VersionCauseRestored ||
		doc.Trimmed != nil || next["expectedApplicationRevision"] == body["expectedApplicationRevision"] {
		t.Fatal("restore failed to retain previous state")
	}
	next["change"] = map[string]string{"operation": "restore", "versionId": history[1].ID}
	if r := postResume(t, e, writer, "standalone-restore-2", next); r.Code != 200 {
		t.Fatalf("undo restore: %d", r.Code)
	}
	checkApp("Present", true)
	doc, _, _ = resumeState(t, e)
	if !reflect.DeepEqual(doc.Units, before.Units) || !reflect.DeepEqual(doc.Trimmed, before.Trimmed) {
		t.Fatal("restore lost omitted units or bullets")
	}
}

func TestStandaloneDocumentMetadataOnly(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.GoDocumentWrites = true
	db := e.database
	db.SeedDocuments()
	writer := e.issueToken(t, false)
	db.Exec(`UPDATE "Application" SET sections=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, `{"order":["skills"],"skillsOf":{"experience:1":["go"]}}`)
	db.Exec(`UPDATE "DocumentVersion" SET units=(SELECT units FROM "Document" WHERE id='doc-resume'),state=`+db.JSONPlaceholder()+` WHERE id='ver-new'`, `{"skillsOf":null}`)
	before, _, body := resumeState(t, e)
	body["change"] = map[string]string{"operation": "restore", "versionId": "ver-new"}
	if r := postResume(t, e, writer, "skills-only-restore", body); r.Code != 200 {
		t.Fatalf("metadata restore: %d", r.Code)
	}
	after, versions, next := resumeState(t, e)
	if !after.UpdatedAt.After(before.UpdatedAt) || !reflect.DeepEqual(before.Units, after.Units) || len(versions) != 4 || versions[1].Cause != domain.VersionCauseBeforeRestore {
		t.Fatal("missing metadata revision or restore point")
	}
	next["change"] = body["change"]
	if r := postResume(t, e, writer, "skills-only-restore-again", next); r.Code != 409 {
		t.Fatalf("identical restore: %d", r.Code)
	}
}

func TestStandaloneDocumentHistory(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.GoDocumentWrites = true
	db := e.database
	db.SeedDocuments()
	token := e.issueToken(t, false)
	db.Exec(`INSERT INTO "DocumentVersion" (id,"documentId",units,cause,detail,"createdAt")
		SELECT 'tied',"documentId",units,cause,detail,"createdAt" FROM "DocumentVersion" WHERE id='ver-old'`)
	_, _, body := resumeState(t, e)
	body["change"] = map[string]string{"operation": "restore", "versionId": "ver-old"}
	if r := postResume(t, e, token, "tied-history-test", body); r.Code != 409 {
		t.Fatalf("ambiguous history: %d", r.Code)
	}
	db.Exec(`DELETE FROM "DocumentVersion" WHERE "documentId"='doc-resume'`)
	// One frozen clock tick throughout, and a document ahead of that clock.
	db.Exec(`UPDATE "Document" SET "updatedAt"=? WHERE id='doc-resume'`, db.Now.Add(time.Hour).Format(time.RFC3339))
	for i := range 51 {
		doc, _, edit := resumeState(t, e)
		edit["change"] = map[string]string{"operation": "edit", "unitId": "summary", "expected": doc.Units[0].Text, "text": fmt.Sprintf("Revision %d", i)}
		if r := postResume(t, e, token, fmt.Sprintf("history-retention-%d", i), edit); r.Code != 200 {
			t.Fatalf("edit %d: %d", i, r.Code)
		}
	}
	doc, versions, _ := resumeState(t, e)
	if len(versions) != 50 || !doc.UpdatedAt.After(db.Now.Add(time.Hour)) || doc.Units[0].Text != "Revision 50" {
		t.Fatal("bounded history or revision clock failed")
	}
	for i := 1; i < len(versions); i++ {
		if !versions[i-1].CreatedAt.After(versions[i].CreatedAt) {
			t.Fatal("history ordering lost")
		}
	}
	if _, err := db.Store.GetDocumentVersion(t.Context(), domain.DocumentVersionScope{ApplicationID: "app-sent", ProfileID: "profile-1", Kind: domain.DocumentKindCoverLetter, VersionID: "ver-letter"}); err != nil {
		t.Fatal("another document lost history", err)
	}
}

func TestStandaloneDocumentEmail(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.GoDocumentWrites = true
	db := e.database
	db.SeedDocuments()
	db.Exec(`UPDATE "Document" SET units=`+db.JSONPlaceholder()+` WHERE id='doc-email'`, `[{"id":"to","label":"To","text":"test@example.com"}]`)
	doc, err := db.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindEmail)
	if err != nil {
		t.Fatal(err)
	}
	_, _, body := resumeState(t, e)
	body["documentId"], body["expectedDocumentRevision"], body["expectedLatestVersionId"] = doc.ID, doc.UpdatedAt, nil
	h := bearer(e.issueToken(t, false))
	h["Idempotency-Key"] = "clear-recipient-test"
	path := strings.Replace(resumeChanges, "RESUME", "EMAIL", 1)
	body["change"] = json.RawMessage(`{"operation":"edit","unitId":"to","text":"other","text":"","expected":"test@example.com"}`)
	if r := e.request(t, "POST", path, body, h); r.Code != 400 {
		t.Fatalf("ambiguous edit: %d", r.Code)
	}
	body["change"] = map[string]string{"operation": "edit", "unitId": "to", "text": " ", "expected": "test@example.com"}
	db.Exec(`INSERT INTO "Job" (id,type,"key","applicationId",input,status,"createdAt","updatedAt") VALUES
		('legacy-writing','write-email','email:app-sent','app-sent','{}','QUEUED',?,?)`, db.Now, db.Now)
	if r := e.request(t, "POST", path, body, h); r.Code != 409 {
		t.Fatalf("edited during a pending rewrite: %d", r.Code)
	}
	db.Exec(`DELETE FROM "Job" WHERE id='legacy-writing'`)
	if r := e.request(t, "POST", path, body, h); r.Code != 200 {
		t.Fatalf("clearing recipient: %d", r.Code)
	}
	next, err := db.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindEmail)
	if err != nil || next.Units[0].Text != "" || next.VersionCount != 2 {
		t.Fatal("recipient was not cleared or baseline missing")
	}
}
