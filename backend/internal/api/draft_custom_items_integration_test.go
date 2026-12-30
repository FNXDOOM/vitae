//go:build integration

package api

import (
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestDraftCustomItems(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	seedCustomSections(t, e)
	const path = "/api/mobile/v1/applications/app-other/draft-custom-items?profileId=profile-2"
	for _, method := range []string{"GET", "POST"} {
		if e.request(t, method, path, nil, nil).Code != 404 {
			t.Fatal("disabled")
		}
	}
	e.server.config.DraftSections, e.server.config.GoDocumentWrites, e.server.config.DraftCustomItems = true, true, true
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	if !e.server.capabilities(domain.Identity{})["documents.sections.addItem"] || e.server.capabilities(domain.Identity{ReadOnly: true})["documents.sections.addItem"] {
		t.Fatal("unexpected item capabilities")
	}
	db.Exec(`INSERT INTO "CustomSection" (id,"profileId",title,format,"countsAs","updatedAt") VALUES ('sports','profile-2','Sports','INLINE','EXTRA_ACTIVITIES',?),('awards','profile-2','Awards','LINES','EXTRA_ACTIVITIES',?)`, db.Now, db.Now)
	db.Exec(`UPDATE "Document" SET units='[{"id":"custom-entry:custom-item-foreign","label":"Old","text":"Existing"},{"id":"custom-inline:sports","label":"Sports","text":"Tailored","serves":[],"unverified":["Keep"]},{"id":"summary","label":"Summary","text":"Last"}]' WHERE id='doc-other'`)
	db.Exec(`UPDATE "Application" SET sections='{"order":[],"off":["custom:sports","summary"],"future":true}' WHERE id='app-other'`)
	get := func() string {
		t.Helper()
		r := e.request(t, "GET", path, nil, writer)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Tailored") || strings.Contains(r.Body.String(), "custom-section-original") || !strings.Contains(r.Body.String(), `"format":"INLINE"`) {
			t.Fatal("choices", r.Code, r.Body)
		}
		return decodeBody[domain.DraftSectionChoices](t, r).Revision
	}
	item := map[string]any{"title": "Climbing"}
	body := map[string]any{"revision": get(), "confirm": true, "format": "INLINE", "section": "custom:sports", "item": item}
	writer["Idempotency-Key"] = "draft-inline-item"
	post := func(want int, replay bool) {
		t.Helper()
		r := e.request(t, "POST", path, body, writer)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatal("add item", r.Code, r.Body)
		}
	}
	if e.request(t, "POST", path, body, reader).Code != 403 {
		t.Fatal("reader")
	}
	body["confirm"] = false
	post(400, false)
	body["confirm"] = true
	item["id"] = "client-generated"
	post(400, false)
	delete(item, "id")
	body["section"] = "custom:custom-section-original"
	post(409, false)
	body["section"] = "custom:awards"
	post(409, false)
	body["section"] = "custom:sports"
	post(204, false)
	post(204, true)
	item["title"] = "Swimming"
	post(409, false)
	writer["Idempotency-Key"] = "draft-inline-second"
	post(409, false)
	body["revision"] = get()
	post(204, false)
	body["revision"], body["section"], body["format"] = get(), "custom:custom-section-foreign", "ENTRIES"
	writer["Idempotency-Key"] = "draft-another-entry"
	body["item"] = map[string]any{"title": "New", "subtitle": "", "details": "- Added", "link": "", "startYear": nil, "startMonth": nil, "endYear": nil, "endMonth": nil, "current": false}
	post(204, false)
	body["revision"], body["section"], body["format"] = get(), "custom:awards", "LINES"
	writer["Idempotency-Key"] = "draft-another-line"
	body["item"] = map[string]any{"title": "Prize", "link": ""}
	post(204, false)
	d, err := db.Store.GetDocument(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil || len(d.Units) != 5 || d.Units[1].Text != "Added" || d.Units[2].Text != "Tailored\nClimbing\nSwimming" || d.Units[2].Serves == nil || d.Units[2].Unverified == nil || d.Units[3].Text != "Last" || d.Units[4].Text != "Prize" {
		t.Fatal("item order or metadata", err)
	}
	var valid bool
	if err := db.DB.QueryRow(`SELECT CAST(sections AS TEXT) NOT LIKE '%custom:sports%' AND CAST(sections AS TEXT) LIKE '%summary%' AND CAST(sections AS TEXT) LIKE '%future%' AND CAST(frozen AS TEXT) LIKE '%Swimming%' AND (SELECT COUNT(*) FROM "CustomItem")=2 AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'draftCustomItem:%')=4 FROM "Application" WHERE id='app-other'`).Scan(&valid); err != nil || !valid {
		t.Fatal("visibility, ownership or replay", err)
	}
	versions, err := db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil || len(versions) < 5 {
		t.Fatal("item history", err)
	}
	a, err := db.Store.GetApplication(t.Context(), "app-other", "profile-2")
	if err != nil {
		t.Fatal(err)
	}
	writer["Idempotency-Key"] = "restore-first-inline"
	restore := map[string]any{"documentId": d.ID, "expectedApplicationRevision": a.UpdatedAt, "expectedDocumentRevision": d.UpdatedAt, "expectedLatestVersionId": versions[0].ID, "change": map[string]string{"operation": "restore", "versionId": versions[3].ID}}
	if r := e.request(t, "POST", strings.Replace(path, "draft-custom-items", "documents/RESUME/changes", 1), restore, writer); r.Code != 200 {
		t.Fatal("restore", r.Code, r.Body)
	}
	if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) LIKE '%Climbing%' AND CAST(frozen AS TEXT) NOT LIKE '%Swimming%' AND CAST(units AS TEXT) LIKE '%Climbing%' AND CAST(units AS TEXT) NOT LIKE '%Swimming%' FROM "Application" a JOIN "Document" d ON a.id=d."applicationId" WHERE d.id='doc-other'`).Scan(&valid); err != nil || !valid {
		t.Fatal("profile and document history diverged", err)
	}
	db.Exec(`UPDATE "Document" SET units='[]',trimmed='[{"kind":"unit","index":0,"unit":{"id":"custom-inline:sports","label":"Sports","text":"Tailored"}}]' WHERE id='doc-other'`)
	r := e.request(t, "GET", path, nil, writer)
	if r.Code != 200 || strings.Contains(r.Body.String(), "custom:sports") {
		t.Fatal("omitted section offered", r.Code)
	}
	writer["Idempotency-Key"] = "omitted-inline-item"
	body["revision"], body["section"], body["format"], body["item"] = decodeBody[domain.DraftSectionChoices](t, r).Revision, "custom:sports", "INLINE", item
	post(409, false)
}

func TestDraftCustomItemLimits(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	e.server.config.DraftSections, e.server.config.GoDocumentWrites, e.server.config.DraftCustomSections = true, true, true
	const path = "/api/mobile/v1/applications/app-other/draft-custom-sections?profileId=profile-2"
	writer := bearer(e.issueToken(t, false))
	for _, format := range []string{"LINES", "INLINE", "ENTRIES"} {
		t.Run(format, func(t *testing.T) {
			writer["Idempotency-Key"] = "draft-title-limit-" + format
			preview := decodeBody[domain.DraftSectionChoices](t, e.request(t, "GET", path, nil, writer))
			item := map[string]any{}
			limit := 10000
			if format != "INLINE" {
				item["link"] = ""
			}
			if format == "ENTRIES" {
				limit = 3000
				item["subtitle"], item["details"], item["current"] = "", "", false
				item["startYear"], item["startMonth"], item["endYear"], item["endMonth"] = nil, nil, nil, nil
			}
			body := map[string]any{"revision": preview.Revision, "confirm": true, "format": format, "title": "Draft", "item": item}
			title := strings.Repeat("😀", limit/2)
			item["title"] = title + "a"
			if r := e.request(t, "POST", path, body, writer); r.Code != 400 {
				t.Fatal("over limit", r.Code)
			}
			item["title"] = title
			if r := e.request(t, "POST", path, body, writer); r.Code != 204 {
				t.Fatal("at limit", r.Code)
			}
		})
	}
}
