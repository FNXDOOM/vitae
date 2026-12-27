//go:build integration

package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
)

const localReplyPath = "/api/mobile/v1/applications/app-sent/gmail/draft?profileId=profile-1"

type openedReply struct {
	Draft *struct {
		EmailID, Subject, From, Body, Revision string
	}
}

func verifyReplyHandoff(t *testing.T, h *regenerationMixedHarness, bridge, direct *httptest.Server, compare func(string) []byte) {
	t.Helper()
	path := "/api/mobile/v1/applications/" + h.ready.ApplicationID + "/gmail/draft?profileId=" + h.ready.ProfileID
	previous := ""
	for i, text := range []string{"Tuesday works. ありがとう", "Yes, 10:30 👋", ""} {
		var reply openedReply
		if json.Unmarshal(compare(path), &reply) != nil || reply.Draft == nil || reply.Draft.EmailID != "zz-handoff" || reply.Draft.Body != previous || reply.Draft.Revision != auth.HashToken(previous) {
			t.Fatal("reply changed during handoff")
		}
		body := map[string]string{"emailId": reply.Draft.EmailID, "revision": reply.Draft.Revision, "body": text}
		writer, other := bridge, direct
		if i%2 != 0 {
			writer, other = direct, bridge
		}
		save := fullstackRequest(t, writer.Client(), writer.URL, h, "POST", path, body, "")
		if save.status != 200 || strings.TrimSpace(string(save.body)) != `{"applied":true}` {
			t.Fatalf("save reply %d: %d", i, save.status)
		}
		body["body"] = "stale"
		if stale := fullstackRequest(t, other.Client(), other.URL, h, "POST", path, body, ""); stale.status != 409 {
			t.Fatalf("stale reply %d: %d", i, stale.status)
		}
		previous = text
	}
	if h.mustCount(`SELECT COUNT(*) FROM "EmailMessage" WHERE id='zz-handoff' AND "replyDraft"='' AND body='Saved text'`) != 1 ||
		h.mustCount(`SELECT COUNT(*) FROM "EmailMessage" WHERE direction='OUTGOING'`) != 0 {
		t.Fatal("unexpected delivery or saved message changes")
	}
}

func TestStandaloneReplyDraft(t *testing.T) {
	e := standaloneAPI(t)
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	db := e.database
	cfg := &e.server.config
	cfg.GmailDrafts, cfg.GmailReply, cfg.GmailDelivery = true, true, true
	check := func(path string, h map[string]string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		method := "GET"
		if body != nil {
			method = "POST"
		}
		r := e.request(t, method, path, body, h)
		if r.Code != want {
			t.Fatalf("%s %s: %d want %d", method, path, r.Code, want)
		}
		return r
	}
	check(localReplyPath, writer, nil, 404)
	cfg.GmailRead = true
	check(localReplyPath, reader, nil, 403)
	check(localReplyPath, nil, nil, 401)
	check(strings.Replace(localReplyPath, "profile-1", "profile-2", 1), writer, nil, 404)
	check(localReplyPath+"&profileId=profile-2", writer, nil, 400)
	for _, h := range []map[string]string{reader, writer} {
		c := decodeBody[sessionResponse](t, check("/api/mobile/v1/session", h, nil, 200)).Capabilities
		web, explicit := c["applications.web"]
		if !explicit || web || c["gmail.drafts"] != (h["Authorization"] == writer["Authorization"]) || c["gmail.reply"] || c["gmail.delivery"] || c["inbox.manage"] {
			t.Fatal("draft permission leaked")
		}
	}
	for _, kind := range []string{"reply", "delivery"} {
		check(strings.Replace(localReplyPath, "/draft", "/"+kind, 1), writer, map[string]string{}, 404)
	}
	open := func() openedReply { return decodeBody[openedReply](t, check(localReplyPath, writer, nil, 200)) }
	if r := check(localReplyPath, writer, nil, 200); strings.TrimSpace(r.Body.String()) != `{"draft":null}` {
		t.Fatal("missing null draft")
	}
	insert := func(id string, stamp time.Time) {
		db.Exec(`INSERT INTO "EmailMessage" (id,"applicationId","gmailId","threadId",direction,subject,"fromAddress",body,"replyDraft","sentAt")
			VALUES (?,'app-sent',?,'draft-thread','INCOMING',?,?,'private message','昨日',?)`, id, "gmail-"+id, strings.Repeat("📬", 151), strings.Repeat("x", 321), stamp.Format(time.RFC3339Nano))
	}
	for _, id := range []string{"a", "b", "dismissed", "handled", "outgoing", "unlinked"} {
		insert(id, db.Now)
	}
	db.Exec(`UPDATE "EmailMessage" SET "dismissedAt"="sentAt" WHERE id='dismissed'`)
	db.Exec(`UPDATE "EmailMessage" SET "handledAt"="sentAt" WHERE id='handled'`)
	db.Exec(`UPDATE "EmailMessage" SET direction='OUTGOING' WHERE id='outgoing'`)
	db.Exec(`UPDATE "EmailMessage" SET "applicationId"=NULL WHERE id='unlinked'`)
	d := open().Draft
	if d == nil || d.EmailID != "b" || d.Subject != strings.Repeat("📬", 150) || len(d.From) != 320 || d.Body != "昨日" || d.Revision != auth.HashToken("昨日") {
		t.Fatal("unexpected draft projection")
	}
	body := map[string]string{"emailId": d.EmailID, "revision": d.Revision, "body": "Thanks 👋"}
	check(localReplyPath, reader, body, 403)
	for _, bad := range []string{"\x00", strings.Repeat("📩", 10001)} {
		check(localReplyPath, writer, map[string]string{"emailId": d.EmailID, "revision": d.Revision, "body": bad}, 400)
	}
	check(localReplyPath, writer, json.RawMessage(`{"emailId":"b","revision":"`+d.Revision+`","body":"first","body":""}`), 400)
	check(localReplyPath, writer, body, 200)
	check(localReplyPath, writer, body, 409)
	d = open().Draft
	if d.Body != body["body"] || d.Revision != auth.HashToken(d.Body) {
		t.Fatal("wrong saved draft")
	}
	body["revision"], body["body"] = d.Revision, ""
	insert("new", db.Now.Add(time.Hour))
	check(localReplyPath, writer, body, 409)
	db.Exec(`UPDATE "EmailMessage" SET "handledAt"="sentAt" WHERE id='new'`)
	check(localReplyPath, writer, body, 200)
	if open().Draft.Body != "" {
		t.Fatal("clear failed")
	}
	db.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-sent'`)
	check(localReplyPath, writer, nil, 404)
	check(localReplyPath, writer, body, 404)
}

func TestStandaloneReplyRace(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.GmailRead, e.server.config.GmailDrafts = true, true
	e.database.Exec(`INSERT INTO "EmailMessage" (id,"applicationId","gmailId","threadId",direction,"sentAt") VALUES ('msg','app-sent','g','t','INCOMING',?)`, decisionStamp)
	start := make(chan struct{})
	results := make(chan int, 2)
	for _, text := range []string{"one", "two"} {
		h := bearer(e.issueToken(t, false))
		go func() {
			<-start
			results <- e.request(t, "POST", localReplyPath, map[string]string{"emailId": "msg", "revision": auth.HashToken(""), "body": text}, h).Code
		}()
	}
	close(start)
	if a, b := <-results, <-results; !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("competing saves: %d, %d", a, b)
	}
}
