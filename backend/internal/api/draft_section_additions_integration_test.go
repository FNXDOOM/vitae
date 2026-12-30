//go:build integration

package api

import (
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestDraftSectionAdditions(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	const path = "/api/mobile/v1/applications/app-other/draft-section-additions?profileId=profile-2"
	for _, m := range []string{"GET", "POST"} {
		if r := e.request(t, m, path, nil, nil); r.Code != 404 {
			t.Fatal("disabled", r.Code)
		}
	}
	e.server.config.DraftSections, e.server.config.GoDocumentWrites, e.server.config.DraftSectionAdditions = true, true, true
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	for _, h := range []map[string]string{reader, writer} {
		caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, h)).Capabilities
		if caps["documents.sections.add"] != (h["Authorization"] == writer["Authorization"]) {
			t.Fatal("capabilities")
		}
	}
	if r := e.request(t, "GET", strings.Replace(path, "profile-2", "profile-1", 1), nil, writer); r.Code != 404 {
		t.Fatal("foreign profile", r.Code)
	}
	db.Exec(`UPDATE "Profile" SET summary='Private profile wording' WHERE id='profile-2'`)
	db.Exec(`UPDATE "Document" SET units='[{"id":"summary","label":"Summary","text":"  "},{"id":"skills","label":"Skills","text":"Keep this","serves":[],"unverified":[]}]',trimmed='[{"kind":"unit","index":0,"unit":{"id":"summary","label":"Summary","text":"Older"}},{"kind":"bullets","unitId":"project:p","label":"Work","lines":["Keep"]}]' WHERE id='doc-other'`)
	db.Exec(`UPDATE "Application" SET sections='{"order":["summary"],"off":["summary","skills"],"future":true}' WHERE id='app-other'`)
	db.Exec(`INSERT INTO "Reference" (id,"profileId",name,email,"createdAt","updatedAt") VALUES ('private-ref','profile-2','Private contact','private@example.invalid',?,?)`, db.Now, db.Now)
	get := func() string {
		t.Helper()
		r := e.request(t, "GET", path, nil, writer)
		if r.Code != 200 || strings.Contains(strings.ToLower(r.Body.String()), "private") {
			t.Fatal("preview", r.Code)
		}
		return decodeBody[map[string]any](t, r)["revision"].(string)
	}
	rev := get()
	body := map[string]any{"revision": rev, "section": "summary", "confirm": true}
	writer["Idempotency-Key"] = "section-restore-001"
	post := func(want int, replay bool) {
		t.Helper()
		r := e.request(t, "POST", path, body, writer)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatal("add", r.Code, r.Body)
		}
	}
	if e.request(t, "POST", path, body, reader).Code != 403 {
		t.Fatal("read only")
	}
	body["confirm"] = false
	post(400, false)
	body["confirm"] = true
	db.SeedJob(storetest.JobFixture{ID: "legacy-add", ApplicationID: "app-other", Key: "batch", Type: "write-documents", Input: `{}`})
	post(409, false)
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='legacy-add'`)
	db.Exec(`UPDATE "Profile" SET summary='New private wording' WHERE id='profile-2'`)
	post(409, false)
	body["revision"] = get()
	post(204, false)
	post(204, true)
	doc, err := db.Store.GetDocumentRenderContext(t.Context(), "app-other", "profile-2", domain.DocumentKindResume, db.Now)
	if err != nil || len(doc.Units) != 2 || doc.Units[0].Text != "New private wording" || doc.Units[1].Text != "Keep this" || doc.Units[1].Serves == nil || doc.Units[1].Unverified == nil || len(doc.Trimmed) != 1 || doc.Trimmed[0].Kind != "bullets" {
		t.Fatal("merge", err)
	}
	body["section"] = "references"
	post(409, false)
	writer["Idempotency-Key"] = "section-restore-002"
	body["revision"] = get()
	db.Exec(`UPDATE "Reference" SET email='changed@example.invalid' WHERE id='private-ref'`)
	post(409, false)
	body["revision"] = get()
	post(204, false)
	var valid bool
	if err := db.DB.QueryRow(`SELECT CAST(sections AS TEXT) LIKE '%future%' AND CAST(sections AS TEXT) LIKE '%withReferences%' AND CAST(sections AS TEXT) LIKE '%skills%' AND (SELECT COUNT(*) FROM "DocumentVersion" WHERE "documentId"='doc-other')>=2 FROM "Application" WHERE id='app-other'`).Scan(&valid); err != nil || !valid {
		t.Fatal("layout or history", err)
	}
	db.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-other'`, db.Now)
	post(404, false)
}

func TestDraftSectionAdditionGroups(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	seedCustomSections(t, e)
	e.server.config.DraftSections, e.server.config.GoDocumentWrites, e.server.config.DraftSectionAdditions = true, true, true
	const path = "/api/mobile/v1/applications/app-other/draft-section-additions?profileId=profile-2"
	writer := bearer(e.issueToken(t, false))
	db.Exec(`INSERT INTO "Experience" (id,"profileId",role,company,volunteering,bullets,sort,"updatedAt") VALUES
		('v1','profile-2','Helper','Local',true,'Original',1,?),
		('v2','profile-2','Coach','Local',true,'New volunteer',2,?),
		('paid','profile-2','Lead','Local',false,'Paid work',3,?)`, db.Now, db.Now, db.Now)
	db.Exec(`UPDATE "Document" SET units='[{"id":"experience:v1","label":"Edited","text":"Tailored","unverified":["verify"]}]',
		trimmed='[{"kind":"bullets","unitId":"experience:v1","label":"Edited","lines":["extra"]}]' WHERE id='doc-other'`)
	db.Exec(`UPDATE "Application" SET sections=NULL WHERE id='app-other'`)
	for _, section := range []string{"volunteering", "custom:custom-section-foreign"} {
		preview := e.request(t, "GET", path, nil, writer)
		if preview.Code != 200 || strings.Contains(preview.Body.String(), "custom-section-original") {
			t.Fatal("profile boundary", preview.Code)
		}
		options := decodeBody[domain.DraftSectionChoices](t, preview)
		writer["Idempotency-Key"] = "section-group-" + options.Revision[:12]
		body := map[string]any{"section": section, "revision": options.Revision, "confirm": true}
		if r := e.request(t, "POST", path, body, writer); r.Code != 204 {
			t.Fatal(section, r.Code, r.Body)
		}
	}
	doc, err := db.Store.GetDocumentRenderContext(t.Context(), "app-other", "profile-2", domain.DocumentKindResume, db.Now)
	if err != nil || len(doc.Units) != 3 || doc.Units[0].Text != "Tailored" || doc.Units[0].Unverified == nil || len(*doc.Units[0].Unverified) != 1 ||
		doc.Units[1].Text != "New volunteer" || doc.Units[2].ID != "custom-entry:custom-item-foreign" || len(doc.Trimmed) != 0 {
		t.Fatal("section isolation, omissions or tailored wording", err)
	}
	var inherited bool
	if err := db.DB.QueryRow(`SELECT sections IS NULL FROM "Application" WHERE id='app-other'`).Scan(&inherited); err != nil || !inherited {
		t.Fatal("lost inherited layout", err)
	}
}
