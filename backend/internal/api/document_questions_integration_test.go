//go:build integration

package api

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestStandaloneDocumentQuestions(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	token := e.issueWorkerToken(t)
	reader := e.issueToken(t, true)
	app, err := db.Store.GetApplication(t.Context(), "app-sent", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	revision := app.UpdatedAt.UTC().Format(time.RFC3339Nano)
	const base = "/api/mobile/v1/applications/app-sent/document-chat"
	const query = "?profileId=profile-1"
	const key = "composer-request-12345"
	send := func(method, sub, token string, body any, want int) *httptest.ResponseRecorder {
		t.Helper()
		var h map[string]string
		if token != "" {
			h = bearer(token)
			h["Idempotency-Key"] = key
		}
		r := e.request(t, method, base+sub+query, body, h)
		if r.Code != want {
			t.Fatalf("%s %s got %d want %d: %s", method, sub, r.Code, want, r.Body)
		}
		return r
	}
	body := map[string]any{"expectedApplicationRevision": revision, "text": "Change the posting"}
	send("POST", "/posting", "", body, 404)
	send("POST", "/questions", "", body, 404)
	e.server.config.DocumentChat = true
	e.server.config.PostingReply = true
	send("POST", "/posting", reader, body, 403)
	send("POST", "/posting", token, body, 204)
	if send("POST", "/posting", token, body, 204).Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("lost immediate receipt")
	}
	body["text"] = "What should I clarify?"
	send("POST", "/posting", token, body, 409)
	var jobs int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "Job"`).Scan(&jobs); err != nil || jobs != 0 {
		t.Fatal("immediate reply enqueued jobs", err)
	}
	before, err := db.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`INSERT INTO "Fact" (id,"applicationId",text,sort,"updatedAt") VALUES ('fact-q','app-sent','fixture fact',1,?)`, db.Now)
	db.Exec(`INSERT INTO "Note" (id,"applicationId",body,"createdAt","updatedAt") VALUES ('private-q','app-sent','PRIVATE-NOTE',?,?)`, db.Now, db.Now)
	for i := 0; i < 11; i++ {
		text := "Earlier message"
		if i == 0 {
			text = "SKIP-OLD"
		}
		if i == 10 {
			text = "Prior request"
		}
		db.Exec(`INSERT INTO "ChatMessage" (id,"applicationId",role,text,"targetUnit","createdAt") VALUES (?,'app-sent','USER',?,'Summary',?)`, string(rune('a'+i)), text, db.Now.Add(time.Duration(i+2)*time.Second))
	}
	calls := enableComposerFixture(t, e, true)
	for _, pair := range []struct {
		token  string
		writer bool
	}{{reader, false}, {token, true}} {
		caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, bearer(pair.token))).Capabilities
		if caps["documents.ask"] != pair.writer || caps["documents.postingReply"] != pair.writer || !caps["documents.aiLookup"] {
			t.Fatal("incorrect composer permissions")
		}
	}
	send("POST", "/questions", reader, body, 403)
	body["targetUnitId"] = "summary"
	send("POST", "/questions", token, body, 400)
	delete(body, "targetUnitId")
	body["expectedApplicationRevision"] = app.UpdatedAt.Add(time.Second).Format(time.RFC3339Nano)
	send("POST", "/questions", token, body, 409)
	body["expectedApplicationRevision"] = revision
	if calls.Load() != 0 {
		t.Fatal("refused question dispatched")
	}
	start := decodeBody[documentAIStatus](t, send("POST", "/questions", token, body, 202))
	send("GET", "/questions", reader, nil, 404)
	deadline := time.Now().Add(10 * time.Second)
	for {
		status := decodeBody[documentAIStatus](t, send("GET", "/questions", token, nil, 200))
		if status.JobID != start.JobID || status.Status == "UNKNOWN" || status.Status == "FAILED" || time.Now().After(deadline) {
			t.Fatal("question status", status.Status)
		}
		if status.Status == "DONE" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if send("POST", "/questions", token, body, 200).Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("missing replay")
	}
	body["text"] = "Another question"
	send("POST", "/questions", token, body, 409)
	chat := send("GET", "", token, nil, 200).Body.String()
	if calls.Load() != 1 || strings.Count(chat, "Ask about team size.") != 1 || strings.Count(chat, "What should I clarify?") != 1 || strings.Count(chat, "I can change the resume") != 1 || strings.Contains(chat, "undoRevision") {
		t.Fatal("unexpected chat or duplicate call", calls.Load())
	}
	after, err := db.Store.GetDocument(t.Context(), "app-sent", "profile-1", domain.DocumentKindResume)
	if err != nil || !before.UpdatedAt.Equal(after.UpdatedAt) || before.VersionCount != after.VersionCount || after.Units[0].Text != "Current summary" {
		t.Fatal("answer edited a document", err)
	}
	owner := regenerationIntegrationTokenID(t, e, token)
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id=?`, owner)
	send("POST", "/questions", token, body, 403)
	e.server.config.DocumentQuestions = false
	e.server.config.IndependentDocumentAI = false
	e.server.config.DocumentAIStatus = true
	send("POST", "/questions", "", body, 404)
	recovered := decodeBody[documentAIStatus](t, send("GET", "/questions", token, nil, 200))
	if recovered.JobID != start.JobID || recovered.Status != "DONE" {
		t.Fatal("lost read-only question recovery")
	}
	db.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-sent'`)
	send("GET", "/questions", token, nil, 404)
	db.Exec(`UPDATE "Application" SET "awaitingReview"=false WHERE id='app-sent'`)
	db.Exec(`DELETE FROM "PersonalToken" WHERE id=?`, owner)
	send("GET", "/questions", token, nil, 401)
	if calls.Load() != 1 {
		t.Fatal("recovery dispatched another call")
	}
}
