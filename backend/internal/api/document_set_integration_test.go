//go:build integration

package api

import (
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func seedDocumentSet(e *testAPI) {
	db := e.database
	db.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES
		('draft-letter','app-empty','COVER_LETTER',`+db.JSONPlaceholder()+`,?),
		('draft-cv','app-empty','RESUME',`+db.JSONPlaceholder()+`,?)`,
		`[{"id":"sender","label":"Sender","text":"PRIVATE-FRAME"},{"id":"paragraph:1","label":"Opening","text":"First paragraph"},{"id":"recipient","label":"Recipient","text":"PRIVATE-FRAME-RECIPIENT"},{"id":"greeting","label":"Greeting","text":"PRIVATE-FRAME-GREETING"},{"id":"date","label":"Date","text":"PRIVATE-FRAME-DATE"}]`, decisionStamp,
		`[{"id":"summary","label":"Summary","text":"Original summary","unverified":["PRIVATE-NOTE"],"serves":[{"line":"Original summary","requirements":["PRIVATE-LINE"]}]}]`, decisionStamp)
	db.Exec(`INSERT INTO "ChatMessage" (id,"applicationId",role,text,"createdAt") VALUES ('earlier','app-empty','USER','Earlier request',?)`, decisionStamp)
	db.Store = db.Store.WithDocumentSetRefinement()
	e.server.store = db.Store
	e.server.config.DocumentSetRefinement = true
}

func TestStandaloneDocumentSet(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	seedEmailRefinement(e)
	seedDocumentSet(e)
	e.server.config.DocumentSetRefinement = false
	calls := enableComposerFixture(t, e, true)
	ctx := t.Context()
	app, err := db.Store.GetApplication(ctx, "app-empty", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	docs, err := db.Store.ListDocuments(ctx, "app-empty", "profile-1")
	if err != nil || len(docs) != 3 {
		t.Fatal(err)
	}
	originals := map[string]map[string]string{}
	for _, d := range docs {
		originals[string(d.Kind)] = map[string]string{"id": d.ID, "revision": newDocumentSummaryResponse(d).Revision}
	}
	const path = "/api/mobile/v1/applications/app-empty/document-chat/changes?profileId=profile-1"
	writer, reader := bearer(e.issueWorkerToken(t)), bearer(e.issueToken(t, true))
	body := map[string]any{"expectedApplicationRevision": app.UpdatedAt.UTC().Format(time.RFC3339Nano), "text": "Shorten these drafts together", "originals": originals, "confirm": true}
	send := func(method string, headers map[string]string, want int) documentAIStatus {
		t.Helper()
		var data any
		if method == "POST" {
			data = body
		}
		if headers != nil {
			headers["Idempotency-Key"] = "refine-set-123456789"
		}
		r := e.request(t, method, path, data, headers)
		if r.Code != want {
			t.Fatalf("got %d want %d %s", r.Code, want, r.Body)
		}
		if want < 300 {
			return decodeBody[documentAIStatus](t, r)
		}
		return documentAIStatus{}
	}
	send("POST", nil, 404)
	e.server.config.GoDocumentWrites = true
	e.server.config.DocumentSetRefinement = true
	send("POST", reader, 403)
	body["confirm"] = false
	send("POST", writer, 400)
	body["confirm"] = true
	originals["EMAIL"]["extra"] = "ignored?"
	send("POST", writer, 400)
	delete(originals["EMAIL"], "extra")
	originals["EMAIL"]["id"] = "draft-cv"
	send("POST", writer, 400)
	originals["EMAIL"]["id"] = "other"
	send("POST", writer, 409)
	originals["EMAIL"]["id"] = "draft-email"
	db.Exec(`UPDATE "Application" SET status='SENT' WHERE id='app-empty'`)
	send("POST", writer, 409)
	db.Exec(`UPDATE "Application" SET status='DRAFT' WHERE id='app-empty'`)
	if calls.Load() != 0 {
		t.Fatal("ineligible dispatch")
	}
	start := send("POST", writer, 202)
	send("GET", reader, 404)
	deadline := time.Now().Add(10 * time.Second)
	for {
		res := send("GET", writer, 200)
		if res.JobID != start.JobID || res.Status == "FAILED" || res.Status == "UNKNOWN" || time.Now().After(deadline) {
			t.Fatal(res)
		}
		if res.Status == "DONE" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if send("POST", writer, 200).JobID != start.JobID || calls.Load() != 1 {
		t.Fatal("duplicate execution")
	}
	delete(originals, "EMAIL")
	send("POST", writer, 409)
	chatPath := strings.Replace(path, "/changes?", "?", 1)
	chat := decodeBody[store.DocumentChat](t, e.request(t, "GET", chatPath, nil, writer))
	if len(chat.Items) != 3 || len(chat.Items[0].Documents) != 3 || chat.Items[0].UndoRevision == "" {
		t.Fatal("missing grouped undo")
	}
	check := func(want []string, count int) {
		t.Helper()
		for i, k := range []domain.DocumentKind{domain.DocumentKindResume, domain.DocumentKindCoverLetter, domain.DocumentKindEmail} {
			doc, err := db.Store.GetDocument(ctx, "app-empty", "profile-1", k)
			if err != nil || doc.VersionCount != count || len(doc.Units) <= i || doc.Units[i].Text != want[i] {
				t.Fatal("partial change", k, err)
			}
			if i == 2 && doc.Units[0].Text != "private@example.invalid" || i == 1 && doc.Units[0].Text != "PRIVATE-FRAME" {
				t.Fatal("changed private unit")
			}
			if i == 0 && count == 3 && (doc.Units[0].Unverified == nil || doc.Units[0].Serves == nil) {
				t.Fatal("lost verification or mappings")
			}
		}
	}
	check([]string{"New summary", "New paragraph", "New email"}, 2)
	tone := func(want string) {
		t.Helper()
		var got string
		if err := db.DB.QueryRow(`SELECT tone FROM "Application" WHERE id='app-empty'`).Scan(&got); err != nil || got != want {
			t.Fatal("letter tone", got, want, err)
		}
	}
	tone("DIRECT")
	m := chat.Items[0]
	writer["Idempotency-Key"] = "undo-set-123456789"
	undo := map[string]any{"messageId": m.ID, "revision": m.UndoRevision, "confirm": true}
	db.Exec(`UPDATE "Application" SET status='SENT' WHERE id='app-empty'`)
	if res := e.request(t, "POST", chatPath, undo, writer); res.Code != 409 {
		t.Fatal("undo sent drafts", res.Code)
	}
	check([]string{"New summary", "New paragraph", "New email"}, 2)
	db.Exec(`UPDATE "Application" SET status='DRAFT' WHERE id='app-empty'`)
	for range 2 {
		r := e.request(t, "POST", strings.Replace(path, "/changes?", "?", 1), undo, writer)
		if r.Code != 204 {
			t.Fatal("undo", r.Code, r.Body)
		}
	}
	check([]string{"Original summary", "First paragraph", "Original body"}, 3)
	tone(m.PreviousTone)
}
