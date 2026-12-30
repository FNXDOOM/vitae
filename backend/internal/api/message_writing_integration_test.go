//go:build integration

package api

import (
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func enableMessageWriting(e *testAPI) {
	e.server.config.MessageWriting, e.server.config.MessageDrafts = true, true
	e.database.Store = e.database.Store.WithMessageWriting()
	e.server.store = e.database.Store
}

func TestStandaloneMessageWriting(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	const path = "/api/mobile/v1/applications/app-sent/message-writing?profileId=profile-1"
	writer, reader := bearer(e.issueWorkerToken(t)), bearer(e.issueToken(t, true))
	app, err := db.Store.GetApplication(t.Context(), "app-sent", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`UPDATE "Document" SET units=`+db.JSONPlaceholder()+` WHERE id='doc-email'`, `[{"id":"to","label":"To","text":"team@example.invalid"},{"id":"subject","label":"Subject","text":"PRIVATE-ORIGINAL"}]`)
	body := map[string]any{"kind": "follow-up", "confirm": true, "draftRevision": nil, "expectedApplicationRevision": app.UpdatedAt.Format(time.RFC3339Nano)}
	key := "message-writing-001"
	send := func(method string, h map[string]string, want int) documentAIStatus {
		t.Helper()
		if h != nil {
			h["Idempotency-Key"] = key
		}
		var payload any
		if method == "POST" {
			payload = body
		}
		r := e.request(t, method, path, payload, h)
		if r.Code != want {
			t.Fatalf("%s got %d want %d %s", method, r.Code, want, r.Body)
		}
		if want < 300 {
			return decodeBody[documentAIStatus](t, r)
		}
		return documentAIStatus{}
	}
	send("POST", nil, 404)
	send("GET", nil, 404)
	enableMessageWriting(e)
	calls := enableComposerFixture(t, e, true)
	send("POST", reader, 403)
	body["confirm"] = false
	send("POST", writer, 400)
	body["confirm"] = true
	body["kind"] = "accept"
	send("POST", writer, 409)
	body["kind"] = "follow-up"
	run := func(n int32) {
		start := send("POST", writer, 202)
		send("GET", reader, 404)
		deadline := time.Now().Add(8 * time.Second)
		for {
			state := send("GET", writer, 200)
			if state.JobID != start.JobID || state.Status == "FAILED" || state.Status == "UNKNOWN" || time.Now().After(deadline) {
				t.Fatal(state)
			}
			if state.Status == "DONE" {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if send("POST", writer, 200).JobID != start.JobID || calls.Load() != n {
			t.Fatal("duplicate dispatch")
		}
		view := decodeBody[domain.ApplicationMessage](t, e.request(t, "GET", savedMessagePath, nil, reader))
		if view.Draft == nil || view.Draft.Subject != "Checking in" || view.Draft.Body != "Any news?" || view.Draft.To != "team@example.invalid" || view.Draft.Kind != body["kind"] {
			t.Fatal("message readback", view)
		}
		app, err = db.Store.GetApplication(t.Context(), "app-sent", "profile-1")
		if err != nil {
			t.Fatal(err)
		}
		body["expectedApplicationRevision"] = app.UpdatedAt.Format(time.RFC3339Nano)
		body["draftRevision"] = view.Revision
	}
	run(1)
	db.Exec(`UPDATE "Application" SET status='OFFER' WHERE id='app-sent'`)
	key = "message-writing-002"
	send("POST", writer, 409)
	body["kind"] = "more"
	revision := body["draftRevision"]
	body["draftRevision"] = nil
	send("POST", writer, 409)
	body["draftRevision"] = revision
	run(2)
	e.server.config.IndependentDocumentAI = false
	e.server.config.DocumentAIStatus = true
	send("POST", writer, 404)
	send("GET", writer, 200)
	var ok bool
	if err := db.DB.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM "GmailReplyDelivery") AND NOT EXISTS(SELECT 1 FROM "EmailMessage" WHERE direction='OUTGOING') AND NOT EXISTS(SELECT 1 FROM "ChatMessage")`).Scan(&ok); err != nil || !ok {
		t.Fatal("unexpected side effect", err)
	}
}
