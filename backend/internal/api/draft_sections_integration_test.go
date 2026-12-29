//go:build integration

package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestStandaloneDraftSections(t *testing.T) {
	e := standaloneAPI(t)
	const path = "/api/mobile/v1/applications/app-other/draft-sections?profileId=profile-2"
	for _, method := range []string{"GET", "POST"} {
		if e.request(t, method, path, nil, nil).Code != 404 {
			t.Fatal("default route visible")
		}
	}
	e.server.config.DraftSections = true
	reader, writer := bearer(e.issueToken(t, true)), bearer(e.issueToken(t, false))
	for _, headers := range []map[string]string{reader, writer} {
		caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, headers)).Capabilities
		if !caps["documents.sections.read"] || caps["documents.sections.change"] != (headers["Authorization"] == writer["Authorization"]) || caps["documents.appearance.read"] || caps["profile.resumeSections.read"] {
			t.Fatal("section capability scope")
		}
	}
	if r := e.request(t, "GET", path, nil, reader); r.Code != 404 {
		t.Fatal("missing resume", r.Code)
	}
	db := e.database
	db.SeedDocuments()
	db.Exec(`UPDATE "Document" SET units='[{"id":"summary","label":"Summary","text":"Private draft"},{"id":"skills","label":"Skills","text":"Private skills"}]',"themeId"='modern' WHERE id='doc-other'`)
	db.Exec(`UPDATE "Application" SET "followThemeLayout"=true WHERE id='app-other'`)
	db.Exec(`UPDATE "Profile" SET settings='{"resumeSections":"{\"order\":[\"skills\",\"summary\"],\"titles\":{\"summary\":\"Base\"},\"links\":\"ADDRESS\"}"}' WHERE id='profile-2'`)
	read := func() map[string]any {
		t.Helper()
		r := e.request(t, "GET", path, nil, reader)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Private") {
			t.Fatalf("draft projection: %d %s", r.Code, r.Body)
		}
		return decodeBody[map[string]any](t, r)
	}
	post := func(body any, want int, replayed bool) {
		t.Helper()
		r := e.request(t, "POST", path, body, writer)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replayed {
			t.Fatalf("draft edit: %d %s want %d replay=%t", r.Code, r.Body, want, replayed)
		}
	}
	if e.request(t, "GET", strings.Replace(path, "profile-2", "profile-1", 1), nil, reader).Code != 404 {
		t.Fatal("wrong profile")
	}
	before := read()
	if before["applicationId"] != "app-other" || before["followsBase"] != true || before["addresses"] != true || before["split"] != true || len(before["rows"].([]any)) != 2 {
		t.Fatal(before)
	}
	writer["Idempotency-Key"] = "layout-draft-first"
	edit := map[string]any{"revision": before["revision"], "action": "TITLE", "section": "summary", "title": "My work"}
	if e.request(t, "POST", path, edit, reader).Code != 403 {
		t.Fatal("read only")
	}
	post(map[string]any{"revision": before["revision"], "action": "UP", "section": "summary"}, 400, false)
	post(map[string]any{"revision": before["revision"], "action": "FOLLOW", "section": "summary"}, 400, false)
	db.SeedJob(storetest.JobFixture{ID: "legacy-layout-batch", ApplicationID: "app-other", Key: "batch", Type: "write-documents", Input: `{}`})
	post(edit, 409, false)
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='legacy-layout-batch'`)
	post(edit, 204, false)
	post(edit, 204, true)
	after := read()
	if after["followsBase"] != false || after["addresses"] != true || after["revision"] == before["revision"] || after["rows"].([]any)[1].(map[string]any)["title"] != "My work" {
		t.Fatal(after)
	}
	writer["Idempotency-Key"] = "layout-stale-key"
	post(edit, 409, false)
	// A change to private layout fields must also invalidate the revision.
	db.Exec(`UPDATE "Application" SET sections='{"order":["summary","skills"],"withReferences":true,"skillsOf":{"role":["go"]},"future":{"keep":true}}' WHERE id='app-other'`)
	hide := map[string]any{"revision": after["revision"], "action": "HIDE", "section": "skills"}
	post(hide, 409, false)
	hide["revision"] = read()["revision"]
	post(hide, 204, false)
	var raw string
	var stored map[string]any
	if err := db.DB.QueryRow(`SELECT sections FROM "Application" WHERE id='app-other'`).Scan(&raw); err != nil || json.Unmarshal([]byte(raw), &stored) != nil || stored["withReferences"] != true || stored["skillsOf"] == nil || stored["future"] == nil {
		t.Fatal(err, raw)
	}
	doc, err := db.Store.GetDocumentRenderContext(t.Context(), "app-other", "profile-2", domain.DocumentKindResume, db.Now)
	if err != nil || len(*doc.ResumeColumns) != 2 || len((*doc.ResumeColumns)[0]) != 0 || len(doc.Units) != 2 {
		t.Fatal("hidden section rendered or content lost", err)
	}
	writer["Idempotency-Key"] = "follow-layout-key"
	follow := map[string]any{"action": "FOLLOW", "revision": read()["revision"]}
	db.Exec(`UPDATE "Profile" SET settings='{"resumeSections":"{\"order\":[\"skills\",\"summary\"],\"titles\":{\"summary\":\"Changed base\"},\"links\":\"ADDRESS\"}"}' WHERE id='profile-2'`)
	post(follow, 409, false)
	follow["revision"] = read()["revision"]
	post(follow, 204, false)
	post(follow, 204, true)
	reset := read()
	if reset["followsBase"] != true || reset["addresses"] != true || reset["rows"].([]any)[1].(map[string]any)["title"] != "Changed base" {
		t.Fatal(reset)
	}
	db.Exec(`UPDATE "Application" SET sections='{"order":42}' WHERE id='app-other'`)
	if r := e.request(t, "GET", path, nil, reader); r.Code != 409 {
		t.Fatal("corrupt layout", r.Code)
	}
	db.Exec(`UPDATE "Application" SET sections=NULL,"awaitingReview"=true WHERE id='app-other'`)
	if r := e.request(t, "GET", path, nil, reader); r.Code != 404 {
		t.Fatal("review draft", r.Code)
	}
	db.Exec(`UPDATE "Application" SET "awaitingReview"=false,"archivedAt"=? WHERE id='app-other'`, decisionStamp)
	if r := e.request(t, "GET", path, nil, reader); r.Code != 404 {
		t.Fatal("archived draft", r.Code)
	}
	db.Exec(`UPDATE "Application" SET "archivedAt"=NULL WHERE id='app-other'`)
	app, err := db.Store.GetApplication(t.Context(), "app-other", "profile-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{ApplicationID: app.ID, ProfileID: "profile-2", To: domain.StatusSent, ExpectedUpdatedAt: app.UpdatedAt, Now: db.Now}); err != nil {
		t.Fatal(err)
	}
	post(follow, 404, false)
	db.Exec(`UPDATE "Application" SET status='DRAFT',"sentAt"=NULL WHERE id='app-other'`)
	post(follow, 409, false)
}
