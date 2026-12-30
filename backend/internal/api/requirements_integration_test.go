//go:build integration

package api

import (
	"testing"
	"time"
)

func enableRequirements(e *testAPI) {
	e.server.config.Activity, e.server.config.Requirements = true, true
}

func seedRequirements(e *testAPI) {
	enableRequirements(e)
	e.database.Exec(`UPDATE "Profile" SET "levelFrom"='mid',"levelTo"='lead' WHERE id='profile-1'`)
	e.database.Exec(`UPDATE "Application" SET "postingText"=?,"match"=NULL WHERE id='app-sent'`, "Design tools\nDutch language")
}

func TestStandaloneRequirements(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	const path = "/api/mobile/v1/applications/app-sent/requirements-check?profileId=profile-1"
	writer, reader := bearer(e.issueWorkerToken(t)), bearer(e.issueToken(t, true))
	app, err := db.Store.GetApplication(t.Context(), "app-sent", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"confirm": true, "expectedApplicationRevision": app.UpdatedAt.Format(time.RFC3339Nano)}
	key := "requirements-key-001"
	send := func(method string, h map[string]string, want int) documentAIStatus {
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
	send("POST", nil, 404)
	send("GET", nil, 404)
	enableRequirements(e)
	calls := enableComposerFixture(t, e, true)
	for _, h := range []map[string]string{writer, reader} {
		caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, h)).Capabilities
		if !caps["activity.requirementsStatus"] || caps["activity.checkRequirements"] != (h["Authorization"] == writer["Authorization"]) {
			t.Fatal("capabilities")
		}
	}
	send("POST", reader, 403)
	body["confirm"] = false
	send("POST", writer, 400)
	body["confirm"] = true
	db.Exec(`UPDATE "Application" SET "postingText"=' ' WHERE id='app-sent'`)
	send("POST", writer, 409)
	db.Exec(`UPDATE "Application" SET "postingText"=?,frozen=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, "Design tools\nDutch language", `{"private":"PRIVATE-FROZEN"}`)
	send("POST", writer, 409) // Missing profile levels must never be guessed.
	if a, err := db.Store.Activity(t.Context(), "app-sent", "profile-1", db.Now, true, ""); err != nil || a.RequirementsCheck != "LEVELS_REQUIRED" {
		t.Fatal("missing levels", err)
	}
	db.Exec(`UPDATE "Profile" SET "levelFrom"='mid',"levelTo"='lead' WHERE id='profile-1'`)
	disableScorer := func() {
		db.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES ('scorer','jev',?)`, db.Now)
	}
	disableScorer()
	send("POST", writer, 409)
	db.Exec(`DELETE FROM "Setting" WHERE key='scorer'`)
	db.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES ('scoringProvider','LOCAL',?)`, db.Now)
	send("POST", writer, 409)
	db.Exec(`DELETE FROM "Setting" WHERE key='scoringProvider'`)
	start := send("POST", writer, 202)
	send("GET", reader, 404)
	deadline := time.Now().Add(10 * time.Second)
	for {
		state := send("GET", writer, 200)
		if state.JobID != start.JobID || state.Status == "FAILED" || state.Status == "UNKNOWN" || time.Now().After(deadline) {
			t.Fatal(state, calls.Load())
		}
		if state.Status == "DONE" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	disableScorer()
	if send("POST", writer, 200).JobID != start.JobID || calls.Load() != 1 {
		t.Fatal("duplicate dispatch")
	}
	body["expectedApplicationRevision"] = db.Now.Add(-time.Hour).Format(time.RFC3339Nano)
	send("POST", writer, 409)
	var untouched bool
	if err := db.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Application" WHERE id='app-sent' AND CAST(frozen AS TEXT) LIKE '%PRIVATE-FROZEN%' AND "matchedWith"='score-posting@3') AND NOT EXISTS(SELECT 1 FROM "PostingScore") AND NOT EXISTS(SELECT 1 FROM "ChatMessage")`).Scan(&untouched); err != nil || !untouched {
		t.Fatal("unexpected side effects", err)
	}
	activity, err := db.Store.Activity(t.Context(), "app-sent", "profile-1", db.Now, true, "")
	if err != nil || len(activity.Match) != 2 || activity.Match[0].Note != "Your portfolio" || activity.Match[1].Addable != "Dutch" || !activity.Revision.After(app.UpdatedAt) {
		t.Fatal("saved match", activity.Match, err)
	}
	e.server.config.IndependentDocumentAI = false
	e.server.config.DocumentAIStatus = true
	send("POST", writer, 404)
	send("GET", writer, 200)
}
