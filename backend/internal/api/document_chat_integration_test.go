//go:build integration

package api

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const chatPath = "/api/mobile/v1/applications/app-sent/document-chat?profileId=profile-1"

func TestStandaloneDocumentChatPages(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.DocumentChat = true
	e.server.config.GoDocumentWrites = true
	db := e.database
	db.SeedDocuments()
	h := bearer(e.issueToken(t, false))
	for i := range 52 {
		db.Exec(`INSERT INTO "ChatMessage"(id,"applicationId",role,text,"createdAt") VALUES (?,'app-sent','AI','Reply',?)`, fmt.Sprintf("reply-%02d", i), db.Now)
	}
	const edit = `{"document":"RESUME","unitId":"summary","text":"Current summary","previousText":"Old"}`
	db.Exec(`UPDATE "ChatMessage" SET edits=`+db.JSONPlaceholder()+` WHERE id='reply-51'`, `[`+edit+`,`+edit+`]`)
	db.Exec(`UPDATE "ChatMessage" SET edits=`+db.JSONPlaceholder()+` WHERE id='reply-50'`, `[{"document":"EMAIL","unitId":"subject","text":"Hello","previousText":null}]`)
	db.Exec(`UPDATE "ChatMessage" SET "previousTone"='WARM',edits=`+db.JSONPlaceholder()+` WHERE id IN ('reply-48','reply-49')`, `[`+edit+`]`)
	type page struct {
		Before string
		Items  []struct{ ID, UndoRevision string }
	}
	first := decodeBody[page](t, e.request(t, "GET", chatPath, nil, h))
	if len(first.Items) != 50 || first.Before != "reply-02" || first.Items[0].ID != "reply-51" {
		t.Fatal("unstable first page")
	}
	for _, item := range first.Items {
		if item.UndoRevision != "" {
			t.Fatal("undo offered for invalid or ambiguous edit", item.ID)
		}
	}
	second := decodeBody[page](t, e.request(t, "GET", chatPath+"&before="+first.Before, nil, h))
	if len(second.Items) != 2 || second.Items[0].ID != "reply-01" || second.Items[1].ID != "reply-00" || second.Before != "" {
		t.Fatal("cursor skipped or repeated messages")
	}
	for _, suffix := range []string{"&before=", "&before=reply-02&before=reply-03", "&extra=true"} {
		if r := e.request(t, "GET", chatPath+suffix, nil, h); r.Code != 400 {
			t.Fatal("invalid cursor", r.Code)
		}
	}
}

func TestStandaloneDocumentChat(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	db.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL,tone='FORMAL' WHERE id='app-sent'`)
	const edits = `[{"document":"RESUME","unitId":"summary","text":"Current summary","unverified":["Check"],"previousText":"Private earlier text","previousUnverified":["Verify"]},{"document":"EMAIL","unitId":"subject","text":"Hello","previousText":"Old subject"}]`
	db.Exec(`INSERT INTO "ChatMessage"(id,"applicationId",role,text,edits,"previousTone","createdAt") VALUES
	('reply','app-sent','AI','Made two changes.',`+db.JSONPlaceholder()+`,'WARM',?),
	('other','app-other','AI','Other profile',NULL,NULL,?),
	('user','app-sent','USER','Make it shorter.',NULL,NULL,?)`, edits, db.Now, db.Now, db.Now.Add(-time.Second))
	writer, reader := e.issueToken(t, false), e.issueToken(t, true)
	if r := e.request(t, "GET", chatPath, nil, nil); r.Code != 404 {
		t.Fatal("disabled GET", r.Code)
	}
	e.server.config.DocumentChat = true
	read := func(token string, editable bool) string {
		t.Helper()
		r := e.request(t, "GET", chatPath, nil, bearer(token))
		if r.Code != 200 || strings.Contains(r.Body.String(), "Private earlier") || strings.Contains(r.Body.String(), "Verify") || strings.Contains(r.Body.String(), "Other profile") {
			t.Fatal("unsafe or missing chat", r.Code)
		}
		data := decodeBody[struct {
			Items []struct {
				ID, UndoRevision string
				Undone           bool
			}
		}](t, r)
		if len(data.Items) != 2 || data.Items[0].ID != "reply" || (data.Items[0].UndoRevision != "") != editable || data.Items[1].UndoRevision != "" {
			t.Fatalf("unexpected messages: %+v", data)
		}
		return data.Items[0].UndoRevision
	}
	read(writer, false)
	if r := e.request(t, "POST", chatPath, nil, nil); r.Code != 404 {
		t.Fatal("disabled write", r.Code)
	}
	e.server.config.GoDocumentWrites = true
	read(reader, false)
	body := map[string]any{"messageId": "reply", "revision": read(writer, true), "confirm": true}
	const key = "document-message-undo"
	post := func(token, key string) *httptest.ResponseRecorder {
		h := bearer(token)
		h["Idempotency-Key"] = key
		return e.request(t, "POST", chatPath, body, h)
	}
	check := func(token string, want int) {
		t.Helper()
		if r := post(token, key); r.Code != want {
			t.Fatalf("undo %d want %d: %s", r.Code, want, r.Body)
		}
	}
	check(reader, 403)
	check(e.issueToken(t, false), 409)
	body["confirm"] = false
	check(writer, 400)
	body["confirm"] = true
	body["previousText"] = "forged"
	check(writer, 400)
	delete(body, "previousText")
	body["messageId"] = "other"
	check(writer, 404)
	body["messageId"] = "reply"
	db.Exec(`UPDATE "Application" SET tone='DIRECT' WHERE id='app-sent'`)
	check(writer, 409)
	db.Exec(`UPDATE "Application" SET tone='FORMAL' WHERE id='app-sent'`)
	db.Exec(`UPDATE "Document" SET units=`+db.JSONPlaceholder()+` WHERE id='doc-email'`, `[{"id":"subject","label":"Subject","text":"Later"}]`)
	check(writer, 409)
	before, history, _ := resumeState(t, e)
	if before.Units[0].Text != "Current summary" || len(history) != 2 {
		t.Fatal("partial undo")
	}
	db.Exec(`UPDATE "Document" SET units=`+db.JSONPlaceholder()+` WHERE id='doc-email'`, `[{"id":"subject","label":"Subject","text":"Hello"}]`)
	start := make(chan struct{})
	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { <-start; results <- post(writer, key) }()
	}
	close(start)
	replays := 0
	for range 2 {
		r := <-results
		if r.Code != 204 {
			t.Fatalf("undo: %d %s", r.Code, r.Body)
		}
		if r.Header().Get("Idempotency-Replayed") == "true" {
			replays++
		}
	}
	doc, history, _ := resumeState(t, e)
	email, err := db.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindEmail)
	if err != nil || replays != 1 || doc.Units[0].Text != "Private earlier text" || doc.Units[0].Unverified == nil || (*doc.Units[0].Unverified)[0] != "Verify" || doc.Units[1].Text != before.Units[1].Text || len(history) != 4 || history[0].Cause != "UNDONE" || email.Units[0].Text != "Old subject" || email.VersionCount != 2 {
		t.Fatal("undo lost content, receipt or version", err)
	}
	var ok bool
	if err := db.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Application" a JOIN "ChatMessage" c ON c."applicationId"=a.id WHERE c.id='reply' AND c.undone AND a.tone='WARM')`).Scan(&ok); err != nil || !ok {
		t.Fatal("undo did not restore tone and mark the reply", err)
	}
	read(writer, false)
	if r := post(writer, "another-message-undo"); r.Code != 409 {
		t.Fatal("repeated undo", r.Code)
	}
	db.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-sent'`)
	check(writer, 404)
	if r := e.request(t, "GET", chatPath, nil, bearer(writer)); r.Code != 404 {
		t.Fatal("pending chat visible")
	}
}
