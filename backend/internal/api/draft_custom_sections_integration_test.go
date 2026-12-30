//go:build integration

package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestDraftCustomSections(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	const path = "/api/mobile/v1/applications/app-other/draft-custom-sections?profileId=profile-2"
	for _, method := range []string{"GET", "POST"} {
		if r := e.request(t, method, path, nil, nil); r.Code != 404 {
			t.Fatal("disabled", r.Code)
		}
	}
	e.server.config.DraftSections, e.server.config.GoDocumentWrites, e.server.config.DraftCustomSections = true, true, true
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	if !e.server.capabilities(domain.Identity{})["documents.sections.create"] || e.server.capabilities(domain.Identity{ReadOnly: true})["documents.sections.create"] {
		t.Fatal("custom section capability")
	}
	if r := e.request(t, "GET", strings.Replace(path, "profile-2", "profile-1", 1), nil, writer); r.Code != 404 {
		t.Fatal("wrong profile", r.Code)
	}
	get := func() string {
		t.Helper()
		r := e.request(t, "GET", path, nil, writer)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Climbing") {
			t.Fatal("preview", r.Code)
		}
		return decodeBody[domain.DraftSectionChoices](t, r).Revision
	}
	item := map[string]any{"title": "Climbing"}
	body := map[string]any{"revision": get(), "confirm": true, "title": "Interests", "format": "INLINE", "item": item}
	writer["Idempotency-Key"] = "own-section-first"
	post := func(want int, replay bool) {
		t.Helper()
		r := e.request(t, "POST", path, body, writer)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatal("create", r.Code, r.Body)
		}
	}
	if e.request(t, "POST", path, body, reader).Code != 403 {
		t.Fatal("reader")
	}
	body["confirm"] = false
	post(400, false)
	body["confirm"] = true
	item["link"] = "unexpected"
	post(400, false)
	delete(item, "link")
	item["title"] = " "
	post(400, false)
	item["title"] = "Climbing"
	db.SeedJob(storetest.JobFixture{ID: "owned-writer", ApplicationID: "app-other", Key: "batch", Type: "write-documents", Input: `{}`})
	post(409, false)
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='owned-writer'`)
	db.Exec(`UPDATE "Profile" SET summary='Draft source' WHERE id='profile-2'`)
	post(409, false)
	body["revision"] = get()
	post(204, false)
	post(204, true)
	versions, err := db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil || len(versions) < 2 {
		t.Fatal("baseline", err)
	}
	baseline := versions[1].ID
	body["title"] = "Awards"
	post(409, false)
	writer["Idempotency-Key"] = "own-section-second"
	body["revision"], body["format"], body["item"] = get(), "LINES", map[string]any{"title": "Prize", "link": "example.org"}
	post(204, false)
	writer["Idempotency-Key"] = "own-section-three"
	body["revision"], body["format"], body["title"] = get(), "ENTRIES", "Talks"
	body["item"] = map[string]any{"title": "Design", "subtitle": "Conference", "details": "- Presented", "link": "", "startYear": 2025, "startMonth": 3, "endYear": nil, "endMonth": nil, "current": true}
	post(204, false)
	var raw string
	var count int
	if err := db.DB.QueryRow(`SELECT frozen,(SELECT COUNT(*) FROM "CustomSection" WHERE "profileId"='profile-2') FROM "Application" WHERE id='app-other'`).Scan(&raw, &count); err != nil || count != 0 {
		t.Fatal("profile isolation", err)
	}
	var saved struct {
		Added   []string
		Profile struct{ CustomSections []domain.CustomSection }
	}
	if json.Unmarshal([]byte(raw), &saved) != nil || len(saved.Added) != 6 || len(saved.Profile.CustomSections) != 3 {
		t.Fatal("own marks")
	}
	d, err := db.Store.GetDocument(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil || len(d.Units) < 3 {
		t.Fatal(err)
	}
	last := d.Units[len(d.Units)-3:]
	if last[0].Text != "Climbing" || last[1].Text != "Prize" || last[2].Label != "Design" || last[2].Text != "Presented" {
		t.Fatal("saved wording", last)
	}
	a, err := db.Store.GetApplication(t.Context(), "app-other", "profile-2")
	if err != nil {
		t.Fatal(err)
	}
	versions, err = db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	writer["Idempotency-Key"] = "restore-before-own"
	restore := map[string]any{"documentId": d.ID, "expectedApplicationRevision": a.UpdatedAt, "expectedDocumentRevision": d.UpdatedAt, "expectedLatestVersionId": versions[0].ID, "change": map[string]string{"operation": "restore", "versionId": baseline}}
	if r := e.request(t, "POST", strings.Replace(path, "draft-custom-sections", "documents/RESUME/changes", 1), restore, writer); r.Code != 200 {
		t.Fatal("restore", r.Code, r.Body)
	}
	var live bool
	if err := db.DB.QueryRow(`SELECT frozen IS NULL FROM "Application" WHERE id='app-other'`).Scan(&live); err != nil || !live {
		t.Fatal("restore did not return to live profile", err)
	}
	writer["Idempotency-Key"] = "own-extension-check"
	db.Exec(`UPDATE "Application" SET frozen='{"profile":{"basics":{},"future":{"value":1}},"edited":["name"],"added":[]}' WHERE id='app-other'`)
	body["revision"] = get()
	post(409, false)
	if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) LIKE '%future%' AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'draftCustomSection:%')=3 FROM "Application" WHERE id='app-other'`).Scan(&live); err != nil || !live {
		t.Fatal("extension or receipt changed", err)
	}
	db.Exec(`UPDATE "Application" SET frozen='{"profile":{"basics":{}},"themes":{}}' WHERE id='app-other'`)
	post(409, false)
	db.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-other'`, db.Now)
	post(404, false)
}
