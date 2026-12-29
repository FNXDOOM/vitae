//go:build integration

package api

import (
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const savedMessagePath = "/api/mobile/v1/applications/app-sent/message-draft?profileId=profile-1"
const savedMessageJSON = `{"kind":"follow-up","to":"jobs@example.test","subject":"Question","body":"Hello","writtenWith":"private-model","at":"2026-01-01T00:00:00Z"}`

func TestStandaloneMessageDraft(t *testing.T) {
	e := standaloneAPI(t)
	for _, method := range []string{"GET", "POST"} {
		if r := e.request(t, method, savedMessagePath, nil, nil); r.Code != 404 {
			t.Fatalf("disabled %s: %d", method, r.Code)
		}
	}
	e.server.config.MessageDrafts = true
	db := e.database
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	for _, h := range []map[string]string{writer, reader} {
		caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, h)).Capabilities
		if !caps["applications.messageDraft.read"] || caps["applications.messageDraft.change"] != (h["Authorization"] == writer["Authorization"]) {
			t.Fatal("capability scope")
		}
	}
	get := func() map[string]any {
		t.Helper()
		r := e.request(t, "GET", savedMessagePath, nil, reader)
		if r.Code != 200 || strings.Contains(r.Body.String(), "private-model") {
			t.Fatalf("read: %d %s", r.Code, r.Body)
		}
		return decodeBody[map[string]any](t, r)
	}
	if get()["draft"] != nil {
		t.Fatal("phantom draft")
	}
	db.Exec(`UPDATE "Application" SET "messageDraft"=? WHERE id='app-sent'`, savedMessageJSON)
	view := get()
	rev := view["revision"].(string)
	if view["draft"].(map[string]any)["body"] != "Hello" {
		t.Fatal(view)
	}
	for _, method := range []string{"GET", "POST"} {
		if r := e.request(t, method, strings.Replace(savedMessagePath, "profile-1", "profile-2", 1), map[string]any{"action": "discard", "revision": rev}, map[string]string{"Authorization": writer["Authorization"], "Idempotency-Key": "other-message-test"}); r.Code != 404 {
			t.Fatalf("wrong profile %s: %d", method, r.Code)
		}
	}
	writer["Idempotency-Key"] = "message-edit-0001"
	post := func(body any, want int, replayed bool) {
		t.Helper()
		r := e.request(t, "POST", savedMessagePath, body, writer)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replayed {
			t.Fatalf("write: %d want %d: %s", r.Code, want, r.Body)
		}
	}
	change := map[string]any{"action": "save", "revision": rev, "subject": "Edited", "body": "Updated"}
	if r := e.request(t, "POST", savedMessagePath, change, reader); r.Code != 403 {
		t.Fatal("reader", r.Code)
	}
	for _, bad := range []string{`"action":"send"`, `"action":"discard","body":""`, `"action":"save","subject":"","body":null`, `"action":"save","to":"other","subject":"a","body":"b"`, `"action":"discard","act\u0069on":"markSent"`} {
		post(`{"revision":"`+rev+`",`+bad+`}`, 400, false)
	}
	post(map[string]any{"action": "save", "revision": rev, "body": "a", "subject": strings.Repeat("😀", 251)}, 400, false)
	db.SeedJob(storetest.JobFixture{ID: "message-job", Type: "write-message", ApplicationID: "app-sent", Key: "message:app-sent", Input: `{}`})
	post(change, 409, false)
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='message-job'`)
	db.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash") VALUES (?,'fixture')`, "follow-up:"+auth.HashToken("app-sent"))
	post(change, 409, false)
	db.Exec(`UPDATE "GmailReplyDelivery" SET "sentId"='older-confirmed-message' WHERE "bodyHash"='fixture'`)
	db.Exec(`UPDATE "Application" SET "messageDraft"=? WHERE id='app-sent'`, strings.Replace(savedMessageJSON, "private-model", "new-model", 1))
	post(change, 409, false)
	db.Exec(`UPDATE "Application" SET "messageDraft"=? WHERE id='app-sent'`, savedMessageJSON)
	post(change, 204, false)
	post(change, 204, true)
	post(map[string]any{"action": "discard", "revision": rev}, 409, false)
	writer["Idempotency-Key"] = "message-discard-0002"
	post(change, 409, false)
	after := get()
	draft := after["draft"].(map[string]any)
	if after["revision"] == rev || draft["body"] != "Updated" || draft["subject"] != "Edited" || draft["to"] != "jobs@example.test" {
		t.Fatal(after)
	}
	var raw string
	if err := db.DB.QueryRow(`SELECT "messageDraft" FROM "Application" WHERE id='app-sent'`).Scan(&raw); err != nil || !strings.Contains(raw, "private-model") || !strings.Contains(raw, "2026-01-01") {
		t.Fatal("metadata lost", err)
	}
	discard := map[string]any{"action": "discard", "revision": after["revision"]}
	post(discard, 204, false)
	post(discard, 204, true)
	if get()["draft"] != nil {
		t.Fatal("draft remains")
	}
	var contacted bool
	check := func(want bool) {
		t.Helper()
		if err := db.DB.QueryRow(`SELECT "contactedAt" IS NOT NULL FROM "Application" WHERE id='app-sent'`).Scan(&contacted); err != nil || contacted != want {
			t.Fatal("contact timestamp", contacted, err)
		}
	}
	check(false)
	db.Exec(`UPDATE "Application" SET "messageDraft"=? WHERE id='app-sent'`, strings.Replace(savedMessageJSON, "follow-up", "accept", 1))
	writer["Idempotency-Key"] = "message-mark-0003"
	sent := map[string]any{"action": "markSent", "revision": get()["revision"]}
	post(sent, 204, false)
	check(true)
	db.Exec(`UPDATE "Application" SET "messageDraft"=? WHERE id='app-sent'`, savedMessageJSON)
	post(sent, 204, true)
	if get()["draft"] == nil {
		t.Fatal("replay cleared replacement")
	}
	db.Exec(`UPDATE "Application" SET "messageDraft"='{"kind":"accept"}' WHERE id='app-sent'`)
	if r := e.request(t, "GET", savedMessagePath, nil, reader); r.Code != 409 {
		t.Fatal("malformed draft", r.Code)
	}
	db.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-sent'`)
	post(sent, 404, false)
	if r := e.request(t, "GET", savedMessagePath, nil, reader); r.Code != 404 {
		t.Fatal("pending review", r.Code)
	}
}

func TestStandaloneMessageDraftConcurrent(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.MessageDrafts = true
	e.database.Exec(`UPDATE "Application" SET "messageDraft"=? WHERE id='app-sent'`, savedMessageJSON)
	writer := bearer(e.issueToken(t, false))
	view := decodeBody[map[string]any](t, e.request(t, "GET", savedMessagePath, nil, writer))
	start := make(chan struct{})
	results := make(chan int, 2)
	for _, action := range []string{"discard", "markSent"} {
		go func() {
			<-start
			h := map[string]string{"Authorization": writer["Authorization"], "Idempotency-Key": "message-race-" + action}
			results <- e.request(t, "POST", savedMessagePath, map[string]any{"action": action, "revision": view["revision"]}, h).Code
		}()
	}
	close(start)
	a, b := <-results, <-results
	if !(a == 204 && b == 409 || a == 409 && b == 204) {
		t.Fatal("expected one winner", a, b)
	}
	var count int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'applicationMessage:%'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("receipts", count, err)
	}
}
