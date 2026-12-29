//go:build integration

package api

import (
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func seedEmailRefinement(e *testAPI) {
	e.database.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL,tone='WARM',company='Tile Workshop',role='Designer',title='Designer' WHERE id='app-empty'`)
	e.database.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES
		('draft-email','app-empty','EMAIL',`+e.database.JSONPlaceholder()+`,?)`, `[{"id":"to","label":"Recipient","text":"private@example.invalid"},{"id":"subject","label":"Subject","text":"Original subject"},{"id":"body","label":"Message","text":"Original body"}]`, decisionStamp)
	e.database.Store = e.database.Store.WithEmailRefinement()
	e.server.store = e.database.Store
	e.server.config.EmailRefinement = true
}

func TestStandaloneEmailRefinement(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	seedEmailRefinement(e)
	e.server.config.EmailRefinement = false
	calls := enableComposerFixture(t, e, true)
	writer, reader := bearer(e.issueWorkerToken(t)), bearer(e.issueToken(t, true))
	const path = "/api/mobile/v1/applications/app-empty/documents/EMAIL/ai"
	const query = "?profileId=profile-1"
	app, err := e.database.Store.GetApplication(t.Context(), "app-empty", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{
		"operation": "refineUnit", "targetUnitId": "subject", "request": "Shorten the application subject",
		"expectedApplicationRevision": app.UpdatedAt.UTC().Format(time.RFC3339Nano),
		"original":                    map[string]string{"id": "draft-email", "revision": regenerationIntegrationRevision(t, e, "app-empty", "profile-1", domain.DocumentKindEmail)},
	}
	send := func(method, suffix string, h map[string]string, data any, want int) documentAIStatus {
		t.Helper()
		if h != nil {
			h["Idempotency-Key"] = "email-refine-test-0001"
		}
		r := e.request(t, method, path+suffix+query, data, h)
		if r.Code != want {
			t.Fatalf("%s: %d want %d %s", method, r.Code, want, r.Body)
		}
		if want < 300 {
			return decodeBody[documentAIStatus](t, r)
		}
		return documentAIStatus{}
	}
	send("POST", "", nil, body, 404)
	send("GET", "", writer, nil, 404)
	e.server.config.EmailRefinement = true
	for _, h := range []map[string]string{writer, reader} {
		caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, h)).Capabilities
		if !caps["documents.emailAIStatus"] || caps["documents.refineEmail"] != (h["Authorization"] == writer["Authorization"]) {
			t.Fatal("wrong email capabilities")
		}
	}
	send("POST", "", reader, body, 403)
	for _, target := range []string{"to", "bad", "summary"} {
		body["targetUnitId"] = target
		send("POST", "", writer, body, 400)
	}
	body["targetUnitId"] = "subject"
	send("POST", "", writer, map[string]any{"operation": "generate", "expectedApplicationRevision": body["expectedApplicationRevision"], "original": nil}, 400)
	e.database.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-empty'`, decisionStamp)
	send("POST", "", writer, body, 409)
	e.database.Exec(`UPDATE "Application" SET "sentAt"=NULL WHERE id='app-empty'`)
	if calls.Load() != 0 {
		t.Fatal("refused request dispatched")
	}
	start := send("POST", "", writer, body, 202)
	deadline := time.Now().Add(10 * time.Second)
	for {
		result := send("GET", "", writer, nil, 200)
		if result.JobID != start.JobID || result.Status == "FAILED" || result.Status == "UNKNOWN" || time.Now().After(deadline) {
			t.Fatal(result)
		}
		if result.Status == "DONE" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	send("GET", "/"+start.JobID, reader, nil, 404)
	if send("GET", "/"+start.JobID, writer, nil, 200).Status != "DONE" || send("POST", "", writer, body, 200).JobID != start.JobID || calls.Load() != 1 {
		t.Fatal("receipt did not recover exactly once")
	}
	e.server.config.IndependentDocumentAI = false
	e.server.config.DocumentAIStatus = true
	send("POST", "", writer, body, 404)
	if send("GET", "", writer, nil, 200).Status != "DONE" {
		t.Fatal("recovery only")
	}
	doc, err := e.database.Store.GetDocument(t.Context(), "app-empty", "profile-1", domain.DocumentKindEmail)
	if err != nil || len(doc.Units) != 3 || doc.Units[0].Text != "private@example.invalid" || doc.Units[1].Text != "New subject" || doc.Units[2].Text != "Original body" || doc.VersionCount != 2 {
		t.Fatal("unexpected email or history", doc, err)
	}
	var safe bool
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Application" WHERE id='app-empty' AND "sentAt" IS NULL AND tone='WARM') AND NOT EXISTS(SELECT 1 FROM "GmailReplyDelivery")`).Scan(&safe); err != nil || !safe {
		t.Fatal("unexpected side effect", err)
	}
}
