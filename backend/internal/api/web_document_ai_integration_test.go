//go:build integration

package api

import (
	"context"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
)

func TestStandaloneFlutterWebAIHTTPS(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_STANDALONE_WEB") != "1" {
		t.Skip("requires a live Flutter Web build and Playwright Chromium")
	}
	root := filepath.Join("..", "..", "..")
	e := standaloneWithFiles(t, filepath.Join(root, "mobile", "build", "web"), "")
	e.server.now = func() time.Time { return time.Now().UTC() }
	e.database.SeedDocuments()
	e.database.Store = e.database.Store.WithWebDocumentAI(e.auth.Fingerprint())
	seedEmailRefinement(e)
	enableEmailWriting(e)
	seedDocumentSet(e)
	seedLocalInterview(e)
	enableInterviewPreparation(e)
	seedRequirements(e)
	e.server.config.GmailRead = true
	e.database.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId","applicationId",direction,subject,body,"sentAt")
		VALUES ('prep-mail','prep-gmail','prep-thread','app-sent','INCOMING','Portfolio review','Saved locally',?)`, e.database.Now.Format(time.RFC3339Nano))
	e.server.config.WebDocumentAI = true
	calls := enableComposerFixture(t, e, true)
	server := httptest.NewTLSServer(e.server)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 75*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join(root, "scripts", "standalone-web-ai-test.mjs"), server.URL)
	cmd.Stdin = strings.NewReader(fixturePassword)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("live web question: %v\n%s", err, output)
	}
	var once bool
	if err := e.database.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM "ChatMessage" WHERE "applicationId"='app-sent' AND role='AI' AND text='Ask about team size.')=1
		AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'document-ai:%')=6
		AND EXISTS(SELECT 1 FROM "Application" WHERE id='app-sent' AND "matchedWith"='score-posting@3')
		AND EXISTS(SELECT 1 FROM "Interview" WHERE id='local-round' AND "prepWrittenWith"='prepare-interview@2' AND notes='Keep this round')
		AND NOT EXISTS (SELECT 1 FROM "GmailReplyDelivery")`).Scan(&once); err != nil || !once || calls.Load() != 6 {
		t.Fatal("question and email were not committed once", err, calls.Load())
	}
	draft, err := e.database.Store.GetDocument(t.Context(), "app-empty", "profile-1", "EMAIL")
	if err != nil || len(draft.Units) != 3 || draft.Units[0].Text != "private@example.invalid" || draft.Units[1].Text != "New subject" || draft.Units[2].Text != "New email" || draft.VersionCount != 5 {
		t.Fatal("whole email readback", err)
	}
	checkPriorEmail(t, e, "Updated body")
}

func webDocumentSession(t *testing.T, e *testAPI) map[string]string {
	t.Helper()
	r := form(t, e, "/login", localOrigin, "", url.Values{"password": {fixturePassword}})
	h := map[string]string{"Origin": localOrigin, "Idempotency-Key": "web-document-start-001"}
	for _, cookie := range r.Result().Cookies() {
		if cookie.Name == auth.SessionCookieName() {
			h["Cookie"] = cookie.Name + "=" + cookie.Value
		}
	}
	scope := e.request(t, "GET", "/api/browser/v1/session", nil, h)
	if scope.Code != 200 {
		t.Fatal("browser bootstrap", scope.Code)
	}
	h[webScopeHeader] = decodeBody[map[string]string](t, scope)["id"]
	return h
}

func TestStandaloneWebDocumentAI(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"index.html", "flutter_bootstrap.js", "main.dart.js"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	e := standaloneWithFiles(t, dir, "")
	e.server.now = func() time.Time { return time.Now().UTC() }
	e.database.SeedDocuments()
	writer, other := webDocumentSession(t, e), webDocumentSession(t, e)
	native := bearer(e.issueWorkerToken(t))
	native["Idempotency-Key"] = writer["Idempotency-Key"]
	e.database.Store = e.database.Store.WithWebDocumentAI(e.auth.Fingerprint())
	e.server.store = e.database.Store
	calls := enableComposerFixture(t, e, true)
	const base = "/api/mobile/v1/applications/app-sent"
	const ai = base + "/documents/RESUME/ai"
	const query = "?profileId=profile-1"
	const ask = base + "/document-chat/questions"
	app := decodeBody[applicationResponse](t, e.request(t, "GET", base+query, nil, writer))
	doc, _, _ := resumeState(t, e)
	change := map[string]any{"operation": "refineUnit", "targetUnitId": "summary", "request": "Shorten this summary", "expectedApplicationRevision": app.Revision, "original": map[string]any{"id": doc.ID, "revision": doc.UpdatedAt}}
	send := func(method, path string, headers map[string]string, body any, want int) documentAIStatus {
		t.Helper()
		r := e.request(t, method, path+query, body, headers)
		if r.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, r.Code, want, r.Body)
		}
		if want >= 300 {
			return documentAIStatus{}
		}
		return decodeBody[documentAIStatus](t, r)
	}
	send("POST", ai, writer, change, 404)
	send("GET", ai, writer, nil, 404)
	send("POST", ask, writer, change, 404)
	withoutCookie := map[string]string{webScopeHeader: writer[webScopeHeader], "Origin": localOrigin}
	send("POST", ai, withoutCookie, change, 404)
	send("POST", ask, withoutCookie, change, 404)
	e.server.config.WebDocumentAI = true
	send("POST", ai, withoutCookie, change, 401)
	send("POST", ask, withoutCookie, change, 401)
	caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, writer)).Capabilities
	if !caps["documents.generate"] || !caps["documents.refineUnit"] || !caps["documents.ask"] || !caps["documents.aiLookup"] || !caps["documents.aiStatus"] || caps["documents.regenerateUnit"] {
		t.Fatal("web capability boundary")
	}
	writer["Origin"] = "https://other.example"
	send("POST", ai, writer, change, 403)
	writer["Origin"] = localOrigin
	if calls.Load() != 0 {
		t.Fatal("refusal dispatched")
	}
	wait := func(path, id string) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for {
			status := send("GET", path, writer, nil, 200)
			if status.JobID != id || status.Status == "UNKNOWN" || status.Status == "FAILED" || time.Now().After(deadline) {
				t.Fatal("unexpected receipt", status)
			}
			if status.Status == "DONE" {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	start := send("POST", ai, writer, change, 202)
	wait(ai, start.JobID)
	send("GET", ai, other, nil, 404)
	send("GET", ai, native, nil, 404)
	send("GET", ai+"/"+start.JobID, other, nil, 404)
	if send("GET", ai+"/"+start.JobID, writer, nil, 200).Status != "DONE" || send("POST", ai, writer, change, 200).JobID != start.JobID {
		t.Fatal("lost browser receipt")
	}
	app = decodeBody[applicationResponse](t, e.request(t, "GET", base+query, nil, writer))
	writer["Idempotency-Key"] = "web-question-start-001"
	other["Idempotency-Key"] = writer["Idempotency-Key"]
	question := map[string]any{"expectedApplicationRevision": app.Revision, "text": "How big is this team?"}
	answer := send("POST", ask, writer, question, 202)
	wait(ask, answer.JobID)
	send("GET", ask, other, nil, 404)
	e.server.config.IndependentDocumentAI = false
	e.server.config.DocumentAIStatus = true
	send("POST", ask, writer, question, 404)
	wait(ask, answer.JobID)
	if r := e.request(t, "DELETE", "/api/mobile/v1/session", nil, writer); r.Code != 204 {
		t.Fatal("logout", r.Code)
	}
	send("GET", ask, writer, nil, 401)
	if calls.Load() != 2 {
		t.Fatal("provider call count", calls.Load())
	}
}
