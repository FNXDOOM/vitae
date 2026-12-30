//go:build integration

package api

import (
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func enableEmailWriting(e *testAPI) {
	e.server.config.EmailWriting = true
	e.server.config.GoDocumentWrites = true
	e.server.config.UndoEmailRewrite = true
	e.database.Store = e.database.Store.WithEmailWriting()
	e.server.store = e.database.Store
}

func checkPriorEmail(t *testing.T, e *testAPI, body string) {
	t.Helper()
	var written string
	if err := e.database.DB.QueryRow(`SELECT units FROM "DocumentVersion" WHERE "documentId"='draft-email' AND cause='WRITTEN'`).Scan(&written); err != nil || !strings.Contains(written, "Application: Designer") || !strings.Contains(written, "Please consider my application.") {
		t.Fatal("missing rewrite", err)
	}
	var raw string
	if err := e.database.DB.QueryRow(`SELECT units FROM "DocumentVersion" WHERE "documentId"='draft-email' AND cause='REFINED' ORDER BY "createdAt" LIMIT 1`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	units := domain.ParseDocumentUnits([]byte(raw))
	if len(units) != 3 || units[0].Text != "private@example.invalid" || units[1].Text != "New subject" || units[2].Text != body {
		t.Fatal("lost refined email version")
	}
	if err := e.database.DB.QueryRow(`SELECT units FROM "DocumentVersion" WHERE "documentId"='draft-email' AND cause='UNDONE'`).Scan(&raw); err != nil || !strings.Contains(raw, body) {
		t.Fatal("lost undone email", err)
	}
	var ok bool
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Document" WHERE id='draft-letter' AND CAST(units AS TEXT) LIKE '%New paragraph%')
		AND EXISTS(SELECT 1 FROM "Document" WHERE id='draft-cv' AND CAST(units AS TEXT) LIKE '%New summary%')
		AND NOT EXISTS(SELECT 1 FROM "GmailReplyDelivery")`).Scan(&ok); err != nil || !ok {
		t.Fatal("lost undo or group changes", err)
	}
}

func TestStandaloneEmailWriting(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	db.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL,tone='WARM',"postingText"='Apply: Casey <apply@example.invalid>' WHERE id='app-empty'`)
	db.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES
		('letter','app-empty','COVER_LETTER',`+db.JSONPlaceholder()+`,?)`, `[{"id":"sender","label":"Sender","text":"PRIVATE-FRAME"},{"id":"paragraph:1","label":"Opening","text":"Letter paragraph."}]`, decisionStamp)
	enableEmailWriting(e)
	calls := enableComposerFixture(t, e, true)
	writer, reader := bearer(e.issueWorkerToken(t)), bearer(e.issueToken(t, true))
	const path = "/api/mobile/v1/applications/app-empty/documents/EMAIL/ai?profileId=profile-1"
	appRevision := func() string {
		app, err := db.Store.GetApplication(t.Context(), "app-empty", "profile-1")
		if err != nil {
			t.Fatal(err)
		}
		return app.UpdatedAt.UTC().Format(time.RFC3339Nano)
	}
	body := map[string]any{"operation": "writeEmail", "original": nil, "expectedApplicationRevision": appRevision()}
	key := "first-email-writing-0001"
	request := func(method string, h map[string]string, want int) documentAIStatus {
		t.Helper()
		if h != nil {
			h["Idempotency-Key"] = key
		}
		var data any
		if method == "POST" {
			data = body
		}
		r := e.request(t, method, path, data, h)
		if r.Code != want {
			t.Fatalf("%s got %d want %d %s", method, r.Code, want, r.Body)
		}
		if want < 300 {
			return decodeBody[documentAIStatus](t, r)
		}
		return documentAIStatus{}
	}
	e.server.config.EmailWriting = false
	request("POST", nil, 404)
	e.server.config.EmailWriting = true
	request("POST", reader, 403)
	body["request"] = "Change the address"
	request("POST", writer, 400)
	delete(body, "request")
	db.Exec(`UPDATE "Application" SET status='SENT' WHERE id='app-empty'`)
	request("POST", writer, 409)
	db.Exec(`UPDATE "Application" SET status='DRAFT' WHERE id='app-empty'`)
	if calls.Load() != 0 {
		t.Fatal("invalid request dispatched")
	}
	for i := 1; i <= 2; i++ {
		start := request("POST", writer, 202)
		deadline := time.Now().Add(10 * time.Second)
		for {
			status := request("GET", writer, 200)
			if status.JobID != start.JobID || status.Status == "FAILED" || status.Status == "UNKNOWN" || time.Now().After(deadline) {
				t.Fatal(status)
			}
			if status.Status == "DONE" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		request("GET", reader, 404)
		if request("POST", writer, 200).JobID != start.JobID || int(calls.Load()) != i {
			t.Fatal("duplicate execution")
		}
		doc, err := db.Store.GetDocument(t.Context(), "app-empty", "profile-1", domain.DocumentKindEmail)
		if err != nil || len(doc.Units) != 3 || doc.Units[1].Text != "Application: Designer" || !strings.Contains(doc.Units[2].Text, "Please consider my application.") || appRevision() == body["expectedApplicationRevision"] {
			t.Fatal("unexpected draft", doc, err)
		}
		if i == 1 {
			if doc.VersionCount != 1 || doc.Units[0].Text != "Casey <apply@example.invalid>" {
				t.Fatal("first version", doc)
			}
			key = "replacement-email-0002"
			body["expectedApplicationRevision"] = appRevision()
			request("POST", writer, 409)
			db.Exec(`UPDATE "Document" SET "writtenWith"=NULL,units=`+db.JSONPlaceholder()+` WHERE "applicationId"='app-empty' AND kind='EMAIL'`, `[{"id":"to","label":"Recipient","text":"private@example.invalid"},{"id":"subject","label":"Subject","text":"Original subject","unverified":[]},{"id":"body","label":"Message","text":"Original body","serves":[]}]`)
			body["original"] = map[string]string{"id": doc.ID, "revision": doc.UpdatedAt.UTC().Format(time.RFC3339Nano)}
		} else if doc.VersionCount != 3 || doc.Units[0].Text != "private@example.invalid" {
			t.Fatal("rewrite lost recipient or baseline", doc)
		} else {
			const docPath = "/api/mobile/v1/applications/app-empty/documents/EMAIL"
			history, err := db.Store.ListDocumentVersions(t.Context(), "app-empty", "profile-1", doc.Kind)
			if err != nil {
				t.Fatal(err)
			}
			change := map[string]string{"operation": "undoEmailRewrite", "jobId": start.JobID}
			undo := map[string]any{"documentId": doc.ID, "expectedApplicationRevision": appRevision(), "expectedDocumentRevision": doc.UpdatedAt, "expectedLatestVersionId": history[0].ID, "change": change}
			check := func(h map[string]string, want int, replayed bool) {
				t.Helper()
				h["Idempotency-Key"] = "undo-writing-123456"
				resp := e.request(t, "POST", docPath+"/changes?profileId=profile-1", undo, h)
				if resp.Code != want || (resp.Header().Get("Idempotency-Replayed") == "true") != replayed {
					t.Fatalf("undo %d want %d: %s", resp.Code, want, resp.Body)
				}
			}
			handle := func(h map[string]string) string {
				t.Helper()
				resp := e.request(t, "GET", docPath+"?profileId=profile-1&undo=true", nil, h)
				if resp.Code != 200 {
					t.Fatal(resp.Code)
				}
				return decodeBody[struct {
					Job string `json:"undoEmailJobId"`
				}](t, resp).Job
			}
			other := bearer(e.issueToken(t, false))
			e.server.config.UndoEmailRewrite = false
			if handle(writer) != "" {
				t.Fatal("undo exposed while paused")
			}
			check(writer, 404, false)
			e.server.config.UndoEmailRewrite = true
			if handle(writer) != start.JobID || handle(reader) != "" || handle(other) != "" {
				t.Fatal("incorrect email undo ownership")
			}
			check(reader, 403, false)
			check(other, 409, false)
			change["jobId"] = "job_mail_other"
			check(writer, 409, false)
			change["jobId"] = start.JobID
			db.Exec(`UPDATE "Application" SET status='SENT' WHERE id='app-empty'`)
			check(writer, 409, false)
			db.Exec(`UPDATE "Application" SET status='DRAFT' WHERE id='app-empty'`)
			db.Exec(`UPDATE "Document" SET units=`+db.JSONPlaceholder()+` WHERE id=?`, emailChangedUnits, doc.ID)
			check(writer, 409, false)
			db.Exec(`UPDATE "Document" SET units=(SELECT units FROM "DocumentVersion" WHERE id=?) WHERE id=?`, history[0].ID, doc.ID)
			check(writer, 200, false)
			check(writer, 200, true)
			restored, err := db.Store.GetDocument(t.Context(), "app-empty", "profile-1", doc.Kind)
			var reset bool
			if err != nil || restored.VersionCount != 4 || restored.Units[1].Text != "Original subject" || restored.Units[1].Unverified == nil || restored.Units[2].Serves == nil || restored.Units[2].Text != "Original body" || handle(writer) != "" || appRevision() == undo["expectedApplicationRevision"] || db.DB.QueryRow(`SELECT "writtenWith" IS NULL FROM "Document" WHERE kind='EMAIL' AND "applicationId"='app-empty'`).Scan(&reset) != nil || !reset {
				t.Fatal("invalid undo", restored, err)
			}
		}
	}
	var safe bool
	if err := db.DB.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM "GmailReplyDelivery") AND NOT EXISTS(SELECT 1 FROM "ChatMessage" WHERE "applicationId"='app-empty') AND EXISTS(SELECT 1 FROM "Application" WHERE id='app-empty' AND status='DRAFT' AND "sentAt" IS NULL)`).Scan(&safe); err != nil || !safe {
		t.Fatal("side effect", err)
	}
	e.server.config.IndependentDocumentAI = false
	e.server.config.DocumentAIStatus = true
	request("POST", writer, 404)
	request("GET", writer, 200)
}

const emailChangedUnits = `[{"id":"to","label":"Recipient","text":"private@example.invalid"},{"id":"subject","label":"Subject","text":"Changed"},{"id":"body","label":"Message","text":"Changed body"}]`
