//go:build integration

package api

import (
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestDraftEntryDetails(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	const path = "/api/mobile/v1/applications/app-other/draft-entry-details?profileId=profile-2"
	for _, method := range []string{"GET", "POST"} {
		if e.request(t, method, path, nil, nil).Code != 404 {
			t.Fatal("disabled details")
		}
	}
	c := &e.server.config
	c.DraftEntryDetails = true
	c.DraftSections, c.GoDocumentWrites = true, true
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	db.Exec(`UPDATE "Application" SET frozen='{"profile":{"basics":{},"projects":[{"id":"one","name":"Before","bullets":"Private notes","skillIds":["skill"]}],"skills":[{"id":"skill","name":"Design"}],"customSections":[{"id":"talks","format":"ENTRIES","title":"Talks","items":[{"id":"two","title":"Talk","details":"Private notes"}]},{"id":"works","format":"LINES","title":"Works","items":[{"id":"three","title":"Article"}]}]},"edited":["header"],"added":["custom-item:two"]}',sections='{"order":[],"skillsOf":{"project:one":["skill"]}}' WHERE id='app-other'`)
	db.Exec(`UPDATE "Document" SET units='[{"id":"project:one","label":"Before project","text":"Tailored","unverified":["Check this"],"serves":[]},{"id":"custom-entry:two","label":"Talk","text":"Presented"},{"id":"custom-line:three","label":"Article","text":"Published"},{"id":"summary","label":"Summary","text":"Private notes"}]' WHERE id='doc-other'`)
	preview := func() map[string]any {
		t.Helper()
		r := e.request(t, "GET", path, nil, writer)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Private notes") || strings.Contains(r.Body.String(), "Check this") {
			t.Fatal(r.Code, r.Body)
		}
		return decodeBody[map[string]any](t, r)
	}
	for i, key := range []string{"name", "title", "link"} {
		p := preview()
		rows := p["choices"].([]any)
		if len(rows) != 3 {
			t.Fatal(rows)
		}
		row := rows[i].(map[string]any)
		fields := row["fields"].(map[string]any)
		body := map[string]any{"revision": p["revision"], "unitId": row["key"], "confirm": true, "entry": fields}
		writer["Idempotency-Key"] = "entry-details-test-" + key
		if e.request(t, "POST", path, body, reader).Code != 403 {
			t.Fatal("read only")
		}
		post := func(status int) {
			t.Helper()
			if r := e.request(t, "POST", path, body, writer); r.Code != status {
				t.Fatal(key, r.Code, r.Body)
			}
		}
		post(409)
		fields["bullets"] = "forbidden"
		post(400)
		delete(fields, "bullets")
		if i != 2 {
			fields["startYear"] = 1899
			post(400)
			fields["startYear"] = 2024
		}
		fields[key] = []string{"After", "Private talk", "https://example.invalid"}[i]
		post(204)
		post(204)
		writer["Idempotency-Key"] += "stale"
		post(409)
	}
	var frozen, units, layout string
	if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT),CAST(units AS TEXT),CAST(sections AS TEXT) FROM "Application" a JOIN "Document" d ON a.id=d."applicationId" WHERE d.id='doc-other'`).Scan(&frozen, &units, &layout); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"header", "project:one", "custom-item:three", "Private notes", "skill", "https://example.invalid"} {
		if !strings.Contains(frozen, s) {
			t.Fatal(s, frozen)
		}
	}
	for _, s := range []string{"After project", "Private talk", "Check this", "serves", "Tailored", "Presented", "Published"} {
		if !strings.Contains(units, s) {
			t.Fatal(s, units)
		}
	}
	if strings.Count(frozen, "custom-item:two") != 1 || !strings.Contains(layout, "skillsOf") {
		t.Fatal("ownership or skills lost")
	}
	p := preview()
	row := p["choices"].([]any)[0].(map[string]any)
	fields := row["fields"].(map[string]any)
	fields["name"] = "Combined"
	body := map[string]any{"revision": p["revision"], "confirm": true, "entry": fields, "unitId": "project:one", "skills": []string{}, "skillsRevision": p["revision"]}
	writer["Idempotency-Key"] = "combined-entry-edit-1"
	post := func(status int) {
		t.Helper()
		if r := e.request(t, "POST", path, body, writer); r.Code != status {
			t.Fatal(r.Code, r.Body)
		}
	}
	post(400)
	c.DraftEntrySkills = true
	post(409)
	skillPath := strings.Replace(path, "draft-entry-details", "draft-entry-skills", 1)
	body["skillsRevision"] = decodeBody[map[string]any](t, e.request(t, "GET", skillPath, nil, writer))["revision"]
	body["skills"] = []string{"unlinked"}
	post(400)
	body["skills"] = []string{}
	count := func() int {
		var n int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "DocumentVersion" WHERE "documentId"='doc-other'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	n := count()
	post(204)
	post(204)
	if count() != n+1 {
		t.Fatal("combined edit must create exactly one version")
	}
	delete(body, "skills")
	delete(body, "skillsRevision")
	post(409)
	var changed bool
	if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) LIKE '%Combined%' AND CAST(units AS TEXT) LIKE '%Combined project%' AND CAST(units AS TEXT) LIKE '%Tailored%' AND CAST(sections AS TEXT) NOT LIKE '%"skill"%' FROM "Application" a JOIN "Document" d ON a.id=d."applicationId" WHERE d.id='doc-other'`).Scan(&changed); err != nil || !changed {
		t.Fatal("partial edit", err)
	}
	d, err := db.Store.GetDocument(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.Store.GetApplication(t.Context(), "app-other", "profile-2")
	if err != nil {
		t.Fatal(err)
	}
	h, err := db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil || len(h) < 2 {
		t.Fatal(err)
	}
	writer["Idempotency-Key"] = "restore-combined-edit"
	restore := map[string]any{"documentId": d.ID, "expectedApplicationRevision": a.UpdatedAt, "expectedDocumentRevision": d.UpdatedAt, "expectedLatestVersionId": h[0].ID, "change": map[string]string{"operation": "restore", "versionId": h[1].ID}}
	if r := e.request(t, "POST", strings.Replace(path, "draft-entry-details", "documents/RESUME/changes", 1), restore, writer); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) LIKE '%After%' AND CAST(units AS TEXT) LIKE '%After project%' AND CAST(units AS TEXT) LIKE '%Check this%' AND CAST(sections AS TEXT) LIKE '%"skill"%' FROM "Application" a JOIN "Document" d ON a.id=d."applicationId" WHERE d.id='doc-other'`).Scan(&changed); err != nil || !changed {
		t.Fatal("incomplete undo", err)
	}
}
