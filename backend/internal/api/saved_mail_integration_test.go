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

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func verifySavedMailHandoff(t *testing.T, h *regenerationMixedHarness, bridge, direct *httptest.Server) {
	t.Helper()
	profile, app := h.ready.ProfileID, h.ready.ApplicationID
	scope := "?profileId=" + profile
	mail := "/api/mobile/v1/inbox/messages" + scope
	const stamp = "2034-11-02T12:00:00.000Z"
	h.database.Exec(`INSERT INTO "Application" (id,"profileId","updatedAt") VALUES ('destination',?,?)`, profile, stamp)
	h.database.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId",direction,subject,body,"sentAt") VALUES ('zz-handoff','test-gmail','test-thread','INCOMING',?,'Saved text',?)`, strings.Repeat("x", 299)+"📩!", stamp)
	a, err := h.database.Store.GetApplication(t.Context(), app, profile)
	if err != nil {
		t.Fatal(err)
	}
	compare := func(path string) []byte {
		t.Helper()
		read := func(server *httptest.Server) regenerationMixedResponse {
			return fullstackRequest(t, server.Client(), server.URL, h, "GET", path, nil, "")
		}
		old, local := read(bridge), read(direct)
		var x, y any
		if old.status != 200 || local.status != 200 || json.Unmarshal(old.body, &x) != nil || json.Unmarshal(local.body, &y) != nil || !reflect.DeepEqual(x, y) {
			t.Fatalf("mail projections differ for %s: bridge %d, standalone %d", path, old.status, local.status)
		}
		return local.body
	}
	for i, action := range []string{"LINK", "HANDLE", "REOPEN", "MOVE", "UNLINK", "DISMISS"} {
		if action == "HANDLE" {
			verifyReplyHandoff(t, h, bridge, direct, compare)
		}
		view := "linked"
		if action == "LINK" || action == "DISMISS" {
			view = "unlinked"
		}
		var page struct{ Items []domain.InboxMessage }
		if json.Unmarshal(compare(mail+"&view="+view), &page) != nil || len(page.Items) == 0 || page.Items[0].ID != "zz-handoff" {
			t.Fatalf("missing message for %s", action)
		}
		compare("/api/mobile/v1/inbox" + scope)
		compare("/api/mobile/v1/applications/" + app + "/gmail" + scope)
		body := map[string]any{"id": "zz-handoff", "revision": page.Items[0].Revision, "action": action}
		switch action {
		case "LINK", "HANDLE", "REOPEN":
			body["applicationId"], body["applicationRevision"] = app, a.UpdatedAt
		case "MOVE", "UNLINK":
			body["applicationId"], body["applicationRevision"] = "destination", stamp
			if action == "MOVE" {
				body["sourceId"], body["sourceRevision"] = app, a.UpdatedAt
				h.database.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash") VALUES (?,'pending-handoff')`, auth.HashToken("test-gmail"))
				rejected, err := regenerationMixedDo(direct.Client(), direct.URL, "POST", mail, body, h.publicHeaders("saved-mail-handoff-MOVE"))
				if err != nil || rejected.status != 409 || h.mustCount(`SELECT COUNT(*) FROM "EmailMessage" WHERE id='zz-handoff' AND "applicationId"='destination'`) != 0 {
					t.Fatalf("pending delivery must block move: %d %v", rejected.status, err)
				}
				h.database.Exec(`DELETE FROM "GmailReplyDelivery" WHERE "bodyHash"='pending-handoff'`)
			}
		}
		writers := []*httptest.Server{bridge, direct}
		if i%2 == 1 {
			writers[0], writers[1] = direct, bridge
		}
		for attempt, server := range writers {
			res := fullstackRequest(t, server.Client(), server.URL, h, "POST", mail, body, "saved-mail-handoff-"+action)
			if res.status != 204 || (res.header.Get("Idempotency-Replayed") == "true") != (attempt == 1) {
				t.Fatalf("%s attempt %d: %d", action, attempt, res.status)
			}
		}
	}
	if h.mustCount(`SELECT COUNT(*) FROM "EmailMessage" WHERE id='zz-handoff' AND body='' AND "dismissedAt" IS NOT NULL`) != 1 {
		t.Fatal("dismissal failed")
	}
}

func TestStandaloneSavedMail(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	const inbox = "/api/mobile/v1/inbox?profileId=profile-1"
	const gmail = "/api/mobile/v1/applications/app-sent/gmail?profileId=profile-1"
	const mail = "/api/mobile/v1/inbox/messages?profileId=profile-1"
	const linked, shared = mail + "&view=linked", mail + "&view=unlinked"
	get := func(path string, h map[string]string, code int) *httptest.ResponseRecorder {
		t.Helper()
		r := e.request(t, "GET", path, nil, h)
		if r.Code != code {
			t.Fatalf("%s got %d want %d", path, r.Code, code)
		}
		return r
	}
	for _, path := range []string{inbox, gmail, linked} {
		get(path, writer, 404)
	}
	e.server.config.GmailRead = true
	e.server.config.GmailDelivery = true
	e.server.config.GmailReply = true
	get(linked, writer, 404)
	get(inbox, nil, 401)
	get(gmail+"&profileId=profile-1", reader, 400)
	get(strings.Replace(gmail, "profile-1", "profile-2", 1), reader, 404)
	get(strings.Replace(gmail, "app-sent", "missing", 1), reader, 404)
	get(strings.Replace(gmail, "/gmail", "/gmail/draft", 1), writer, 404)
	for _, set := range []string{`"archivedAt"='2026-01-02'`, `"awaitingReview"=true`} {
		db.Exec(`UPDATE "Application" SET ` + set + ` WHERE id='app-sent'`)
		get(gmail, writer, 404)
		db.Exec(`UPDATE "Application" SET "archivedAt"=NULL,"awaitingReview"=false WHERE id='app-sent'`)
	}
	type page struct{ Items []map[string]string }
	if items := decodeBody[page](t, get(gmail, reader, 200)).Items; items == nil || len(items) != 0 {
		t.Fatal("expected empty conversation")
	}
	insert := func(id string, app any, dir, sub string, at time.Time) {
		db.Exec(`INSERT INTO "EmailMessage" (id,"applicationId","gmailId","threadId",direction,subject,body,"fromAddress","sentAt")
			VALUES (?,?,?,'private-thread',?,?,'private text','private@example.test',?)`, id, app, "private-"+id, dir, sub, at.Format(time.RFC3339Nano))
	}
	for i := range 22 {
		id := fmt.Sprintf("item-%02d", i)
		insert(id, "app-sent", "INCOMING", id, db.Now.Add(-time.Hour))
	}
	insert("other", "app-other", "INCOMING", "foreign mail", db.Now)
	insert("shared", nil, "INCOMING", "shared mail", db.Now)
	insert("gone", "app-sent", "INCOMING", "deleted", db.Now)
	insert("answered", "app-sent", "INCOMING", "answered", db.Now)
	insert("out", "app-sent", "OUTGOING", "my reply", db.Now)
	insert("long", "app-sent", "INCOMING", strings.Repeat("x", 299)+"📩!", db.Now.Add(time.Minute))
	db.Exec(`UPDATE "EmailMessage" SET "handledAt"="sentAt" WHERE id='answered'`)
	db.Exec(`UPDATE "EmailMessage" SET "dismissedAt"="sentAt" WHERE id='gone'`)
	for _, path := range []string{inbox, gmail} {
		r := get(path, reader, 200)
		items := decodeBody[page](t, r).Items
		if len(items) != 20 || strings.Contains(r.Body.String(), "private") || strings.Contains(r.Body.String(), "deleted") || strings.Contains(r.Body.String(), "foreign") || strings.Contains(r.Body.String(), "shared") {
			t.Fatal("unexpected header projection")
		}
		for _, item := range items {
			if len(item) != 3 {
				t.Fatal("header field leak")
			}
		}
		if path == inbox {
			if items[0]["subject"] != strings.Repeat("x", 299)+"📩" || items[0]["applicationId"] != "app-sent" || items[1]["subject"] != "item-21" || items[19]["subject"] != "item-03" {
				t.Fatal("unanswered order or scope")
			}
		} else if items[0]["subject"] != strings.Repeat("x", 299)+"�" || items[1]["direction"] != "OUTGOING" || items[2]["subject"] != "answered" {
			t.Fatal("conversation header order or truncation")
		}
	}
	e.server.config.InboxManage = true
	e.server.config.InboxMove = true
	for _, h := range []map[string]string{writer, reader} {
		c := decodeBody[sessionResponse](t, get("/api/mobile/v1/session", h, 200)).Capabilities
		writable := h["Authorization"] == writer["Authorization"]
		if !c["inbox.read"] || !c["gmail.read"] || c["inbox.manage"] != writable || c["inbox.move"] != writable || c["gmail.reply"] || c["gmail.delivery"] || c["gmail.drafts"] {
			t.Fatal("incorrect saved mail permissions")
		}
	}
	get(shared, reader, 403)
	get(linked, reader, 403)
	type messages struct {
		Items      []domain.InboxMessage
		NextCursor string
	}
	p := decodeBody[messages](t, get(shared, writer, 200))
	if len(p.Items) != 1 || p.Items[0].ID != "shared" || p.Items[0].Body != "private text" {
		t.Fatal("unexpected shared mail")
	}
	p = decodeBody[messages](t, get(linked, writer, 200))
	if len(p.Items) != 20 || p.NextCursor == "" || p.Items[0].ID != "long" {
		t.Fatal("unexpected linked page")
	}
	if len(decodeBody[messages](t, get(linked+"&after="+p.NextCursor, writer, 200)).Items) != 4 {
		t.Fatal("unexpected second page")
	}
	app, err := db.Store.GetApplication(t.Context(), "app-sent", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	message := p.Items[0]
	writer["Idempotency-Key"] = "standalone-mail-handle"
	ambiguous := json.RawMessage(`{"id":"shared","revision":"` + decodeBody[messages](t, get(shared, writer, 200)).Items[0].Revision + `","action":"LINK","action":"DISMISS"}`)
	if got := e.request(t, "POST", mail, ambiguous, writer); got.Code != 400 {
		t.Fatalf("ambiguous dismissal: %d", got.Code)
	}
	body := map[string]any{"id": "long", "action": "HANDLE", "revision": message.Revision, "applicationId": app.ID, "applicationRevision": app.UpdatedAt}
	for i := range 2 {
		r := e.request(t, "POST", mail, body, writer)
		if r.Code != 204 || (r.Header().Get("Idempotency-Replayed") == "true") != (i == 1) {
			t.Fatalf("handle attempt %d: %d", i, r.Code)
		}
	}
	if strings.Contains(get(inbox, writer, 200).Body.String(), "📩") {
		t.Fatal("handled message still in inbox")
	}
	body["action"] = "UNLINK"
	body["revision"] = decodeBody[messages](t, get(linked, writer, 200)).Items[0].Revision
	writer["Idempotency-Key"] = "standalone-mail-unlink"
	if r := e.request(t, "POST", mail, body, writer); r.Code != 409 {
		t.Fatalf("mixed thread: %d", r.Code)
	}
}
