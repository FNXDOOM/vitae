//go:build integration

package api

import (
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestDraftEntryOmissions(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	e.server.config.GoDocumentWrites, e.server.config.DraftSections, e.server.config.DraftProfilePull = true, true, true
	db.Exec(`INSERT INTO "Project"(id,"profileId",name,bullets,"updatedAt") VALUES ('held','profile-2','Shared name','Shared text',?)`, db.Now)
	db.Exec(`UPDATE "Application" SET frozen='{"profile":{"basics":{},"projects":[{"id":"held","name":"Own name","bullets":"Own text","skillIds":[]}]},"edited":["project:held"],"added":[]}',sections='{"order":[],"off":["projects","summary"]}' WHERE id='app-other'`)
	db.Exec(`UPDATE "Document" SET units='[]',trimmed='[{"kind":"unit","index":0,"unit":{"id":"project:held","label":"Own name","text":"Omitted"}}]' WHERE id='doc-other'`)
	const path = "/api/mobile/v1/applications/app-other/draft-profile-pull?profileId=profile-2"
	writer := bearer(e.issueToken(t, false))
	r := e.request(t, "GET", path, nil, writer)
	if r.Code != 200 || !strings.Contains(r.Body.String(), "Own name") || strings.Contains(r.Body.String(), "Own text") {
		t.Fatal("manual details", r.Code, r.Body)
	}
	writer["Idempotency-Key"] = "reinstate-own-project"
	body := map[string]any{"unitId": "project:held", "confirm": true, "revision": decodeBody[domain.DraftSectionChoices](t, r).Revision}
	if r := e.request(t, "POST", path, body, writer); r.Code != 204 {
		t.Fatal("reinstate", r.Code, r.Body)
	}
	var ok bool
	if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) LIKE '%Own name%' AND CAST(units AS TEXT) LIKE '%Shared text%' AND CAST(units AS TEXT) LIKE '%Own name%' AND trimmed IS NULL AND CAST(sections AS TEXT) NOT LIKE '%projects%' AND CAST(sections AS TEXT) LIKE '%summary%' FROM "Application" a JOIN "Document" d ON a.id=d."applicationId" WHERE d.id='doc-other'`).Scan(&ok); err != nil || !ok {
		t.Fatal("manual details, omission or layout lost", err)
	}
}

func TestDraftCustomTransfers(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	c := &e.server.config
	c.DraftSections, c.GoDocumentWrites, c.DraftProfilePush, c.DraftProfilePull = true, true, true, true
	db.Exec(`INSERT INTO "CustomSection" (id,"profileId",title,format,"countsAs","updatedAt") VALUES ('awards','profile-2','Awards','LINES','EXTRA_ACTIVITIES',?)`, db.Now)
	db.Exec(`INSERT INTO "CustomItem" (id,"sectionId",title,"updatedAt") VALUES ('winner','awards','Gold',?),('second','awards','Silver',?)`, db.Now, db.Now)
	db.Exec(`UPDATE "Application" SET frozen='{"profile":{"basics":{},"customSections":[
	{"id":"talks","title":"Talks","format":"ENTRIES","countsAs":"EXTRA_ACTIVITIES","items":[{"id":"first","title":"First","details":"Original"},{"id":"other","title":"Other"}]},
	{"id":"langs","title":"Languages","format":"INLINE","countsAs":"EXTRA_ACTIVITIES","items":[{"id":"old","title":"Old"}]}]},
	"edited":[],"added":["custom:talks","custom-item:first","custom-item:other","custom:langs","custom-item:old"]}',sections='{"order":[],"off":["custom:awards","summary"]}' WHERE id='app-other'`)
	db.Exec(`UPDATE "Document" SET units='[{"id":"custom-entry:first","label":"First","text":"Presented"},{"id":"custom-entry:other","label":"Other","text":"Private"},{"id":"custom-inline:langs","label":"Languages","text":"English\nFrench"}]',trimmed='[{"kind":"unit","index":0,"unit":{"id":"custom-line:winner","label":"Old","text":"Old"}}]' WHERE id='doc-other'`)
	writer := bearer(e.issueToken(t, false))
	transfer := func(op, id, want string) {
		t.Helper()
		path := "/api/mobile/v1/applications/app-other/draft-profile-" + op + "?profileId=profile-2"
		r := e.request(t, "GET", path, nil, writer)
		if r.Code != 200 || !strings.Contains(r.Body.String(), want) {
			t.Fatal(id, r.Code, r.Body)
		}
		body := map[string]any{"unitId": id, "confirm": true, "revision": decodeBody[domain.DraftSectionChoices](t, r).Revision}
		if op == "push" {
			body["share"] = true
		}
		writer["Idempotency-Key"] = "custom-transfer-" + id
		for _, replay := range []bool{false, true} {
			r := e.request(t, "POST", path, body, writer)
			if r.Code != 204 || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
				t.Fatal(id, r.Code, r.Body)
			}
		}
	}
	transfer("pull", "custom-line:winner", "Gold")
	var ok bool
	if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) LIKE '%Gold%' AND CAST(frozen AS TEXT) NOT LIKE '%Silver%' AND trimmed IS NULL AND CAST(sections AS TEXT) NOT LIKE '%custom:awards%' AND CAST(sections AS TEXT) LIKE '%summary%' FROM "Application" a JOIN "Document" d ON d."applicationId"=a.id WHERE d.id='doc-other'`).Scan(&ok); err != nil || !ok {
		t.Fatal("import scope", err)
	}
	versions, err := db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil || len(versions) == 0 {
		t.Fatal("missing import history", err)
	}
	beforeSharing := versions[0].ID
	const pushPath = "/api/mobile/v1/applications/app-other/draft-profile-push?profileId=profile-2"
	// A foreign item ID collision must roll back even the new parent.
	db.Exec(`INSERT INTO "CustomSection" (id,"profileId",title,"updatedAt") VALUES ('foreign','profile-1','Unrelated',?)`, db.Now)
	db.Exec(`INSERT INTO "CustomItem" (id,"sectionId",title,"updatedAt") VALUES ('first','foreign','Unrelated',?)`, db.Now)
	preview := e.request(t, "GET", pushPath, nil, writer)
	writer["Idempotency-Key"] = "custom-foreign-collision"
	body := map[string]any{"unitId": "custom-entry:first", "revision": decodeBody[domain.DraftSectionChoices](t, preview).Revision, "confirm": true, "share": true}
	if r := e.request(t, "POST", pushPath, body, writer); r.Code != 409 {
		t.Fatal("collision", r.Code, r.Body)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*)=0 FROM "CustomSection" WHERE id='talks'`).Scan(&ok); err != nil || !ok {
		t.Fatal("partial parent", err)
	}
	db.Exec(`DELETE FROM "CustomItem" WHERE id='first'`)
	transfer("push", "custom-entry:first", "Presented")
	if err := db.DB.QueryRow(`SELECT COUNT(*)=1 AND MAX(details)='Presented' FROM "CustomItem" WHERE "sectionId"='talks'`).Scan(&ok); err != nil || !ok {
		t.Fatal("shared sibling or old wording", err)
	}
	db.Exec(`UPDATE "CustomSection" SET format='LINES' WHERE id='talks'`)
	if r := e.request(t, "GET", pushPath, nil, writer); r.Code != 200 || strings.Contains(r.Body.String(), "Private") {
		t.Fatal("incompatible parent", r.Code, r.Body)
	}
	db.Exec(`UPDATE "CustomSection" SET format='ENTRIES' WHERE id='talks'`)
	transfer("push", "custom-entry:other", "Private")
	transfer("push", "custom-inline:langs", "French")
	if err := db.DB.QueryRow(`SELECT COUNT(*)=2 AND MIN(title)='English' AND MAX(title)='French' FROM "CustomItem" WHERE "sectionId"='langs'`).Scan(&ok); err != nil || !ok {
		t.Fatal("inline wording", err)
	}
	d, err := db.Store.GetDocument(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.Store.GetApplication(t.Context(), "app-other", "profile-2")
	if err != nil {
		t.Fatal(err)
	}
	versions, err = db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil || len(versions) == 0 {
		t.Fatal(err)
	}
	writer["Idempotency-Key"] = "restore-custom-before-share"
	restore := map[string]any{"documentId": d.ID, "expectedApplicationRevision": a.UpdatedAt, "expectedDocumentRevision": d.UpdatedAt, "expectedLatestVersionId": versions[0].ID, "change": map[string]string{"operation": "restore", "versionId": beforeSharing}}
	if r := e.request(t, "POST", "/api/mobile/v1/applications/app-other/documents/RESUME/changes?profileId=profile-2", restore, writer); r.Code != 200 {
		t.Fatal("restore", r.Code, r.Body)
	}
	if r := e.request(t, "GET", pushPath, nil, writer); r.Code != 200 || len(decodeBody[domain.DraftSectionChoices](t, r).Choices) != 0 {
		t.Fatal("duplicate sharing", r.Code, r.Body)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*)=4 FROM "CustomItem" WHERE "sectionId" IN ('talks','langs')`).Scan(&ok); err != nil || !ok {
		t.Fatal("restore removed shared data", err)
	}
}

func TestDraftEntries(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	const entries = "draft-entries"
	const push = "draft-profile-push"
	const pull = "draft-profile-pull"
	path := func(op string) string { return "/api/mobile/v1/applications/app-other/" + op + "?profileId=profile-2" }
	for _, op := range []string{entries, push, pull} {
		for _, m := range []string{"GET", "POST"} {
			if e.request(t, m, path(op), nil, nil).Code != 404 {
				t.Fatal("disabled", op)
			}
		}
	}
	c := &e.server.config
	c.DraftSections, c.GoDocumentWrites, c.DraftEntries, c.DraftProfilePush, c.DraftProfilePull = true, true, true, true, true
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	for _, op := range []string{entries, push, pull} {
		if r := e.request(t, "GET", strings.Replace(path(op), "profile-2", "profile-1", 1), nil, writer); r.Code != 404 {
			t.Fatal("foreign profile", op, r.Code)
		}
	}
	preview := func(op string) domain.DraftSectionChoices {
		t.Helper()
		r := e.request(t, "GET", path(op), nil, writer)
		if r.Code != 200 {
			t.Fatal(op, r.Code, r.Body)
		}
		return decodeBody[domain.DraftSectionChoices](t, r)
	}
	post := func(op, key string, b map[string]any, code int, replay bool) {
		t.Helper()
		writer["Idempotency-Key"] = "draft-entries-" + key
		r := e.request(t, "POST", path(op), b, writer)
		if r.Code != code || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatal(op, key, r.Code, r.Body)
		}
	}
	for _, section := range []string{"experience", "volunteering", "projects", "education", "certifications", "publications"} {
		entry := map[string]any{"startYear": 2022, "startMonth": nil, "endYear": nil, "endMonth": nil, "current": true}
		switch section {
		case "experience", "volunteering":
			entry["role"], entry["company"], entry["descriptor"], entry["bullets"] = "Mentor", section, "", "- Guided"
		case "projects":
			entry["name"], entry["link"], entry["bullets"] = "Studio", "", "- Built"
		case "education":
			entry["school"], entry["degree"], entry["notes"] = "College", "BA", "Studied"
		case "certifications":
			entry = map[string]any{"name": "Award", "issuer": "Guild", "link": "", "credentialId": "", "year": 2020, "month": nil, "expiryYear": nil, "expiryMonth": nil}
		case "publications":
			entry = map[string]any{"citation": "Paper", "link": ""}
		}
		body := map[string]any{"revision": preview(entries).Revision, "confirm": true, "section": section, "entry": entry}
		if e.request(t, "POST", path(entries), body, reader).Code != 403 {
			t.Fatal("reader")
		}
		entry["id"] = "not-allowed"
		post(entries, section, body, 400, false)
		delete(entry, "id")
		post(entries, section, body, 204, false)
		post(entries, section, body, 204, true)
	}
	const details = "draft-entry-details"
	c.DraftEntryDetails = true
	edits := preview(details)
	if len(edits.Choices) != 6 {
		t.Fatal("missing built-in title lines", edits)
	}
	for _, choice := range edits.Choices {
		field := map[string]string{"experience": "descriptor", "volunteering": "company", "projects": "link", "education": "school", "certifications": "issuer", "publications": "link"}[choice.Format]
		choice.Fields[field] = []byte(`"https://edited.invalid"`)
		body := map[string]any{"revision": preview(details).Revision, "confirm": true, "unitId": choice.Key, "entry": choice.Fields}
		post(details, "details-"+choice.Format, body, 204, false)
		post(details, "details-"+choice.Format, body, 204, true)
	}
	choices := preview(push)
	if len(choices.Choices) != 6 {
		t.Fatal("export choices", choices)
	}
	versions, err := db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil || len(versions) < 7 {
		t.Fatal("missing entry versions", err)
	}
	beforeSharing := versions[0].ID
	blocked := map[string]any{"unitId": choices.Choices[0].Key, "confirm": true, "share": true, "revision": choices.Revision}
	db.SeedJob(storetest.JobFixture{ID: "entry-writer", ApplicationID: "app-other", Key: "batch", Type: "write-documents", Input: `{}`})
	post(push, "blocked", blocked, 409, false)
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='entry-writer'`)
	db.Exec(`UPDATE "Profile" SET summary='Changed before sharing' WHERE id='profile-2'`)
	post(push, "blocked", blocked, 409, false)
	var shared int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "Experience" WHERE role='Mentor'`).Scan(&shared); err != nil || shared != 0 {
		t.Fatal("premature share", err)
	}
	for _, choice := range choices.Choices {
		b := map[string]any{"unitId": choice.Key, "confirm": true, "revision": preview(push).Revision}
		post(push, choice.Key, b, 400, false)
		b["share"] = true
		if e.request(t, "POST", path(push), b, reader).Code != 403 {
			t.Fatal("read-only export")
		}
		post(push, choice.Key, b, 204, false)
		post(push, choice.Key, b, 204, true)
	}
	if len(preview(push).Choices) != 0 {
		t.Fatal("duplicate export")
	}
	for _, query := range []string{
		`SELECT COUNT(*) FROM "Certification" WHERE name='Award' AND issuer='https://edited.invalid' AND "onResumes"=true`,
		`SELECT COUNT(*) FROM "Publication" WHERE citation='Paper' AND link='https://edited.invalid' AND "onResumes"=true`,
		`SELECT COUNT(*) FROM "Project" WHERE name='Studio' AND link='https://edited.invalid'`,
		`SELECT COUNT(*) FROM "Education" WHERE degree='BA' AND school='https://edited.invalid'`,
		`SELECT COUNT(*) FROM "Experience" WHERE descriptor='https://edited.invalid' AND volunteering=false`,
		`SELECT COUNT(*) FROM "Experience" WHERE company='https://edited.invalid' AND volunteering=true`,
	} {
		var count int
		if err := db.DB.QueryRow(query).Scan(&count); err != nil || count != 1 {
			t.Fatal("edited entry export", query, count, err)
		}
	}
	var n int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "Experience" WHERE "profileId"='profile-2' AND role='Mentor' AND bullets='Guided' AND volunteering=true`).Scan(&n); err != nil || n != 1 {
		t.Fatal("volunteer", err, n)
	}
	db.Exec(`INSERT INTO "Project"(id,"profileId",name,bullets,"updatedAt") VALUES ('sync-project','profile-2','First','Original',?)`, db.Now)
	b := map[string]any{"unitId": "project:sync-project", "confirm": true, "revision": preview(pull).Revision}
	db.Exec(`UPDATE "Project" SET name='Changed' WHERE id='sync-project'`)
	post(pull, "import", b, 409, false)
	b["revision"] = preview(pull).Revision
	post(pull, "import", b, 204, false)
	post(pull, "import", b, 204, true)
	db.Exec(`UPDATE "Project" SET name='Latest',bullets='Replace nothing' WHERE id='sync-project'`)
	b["revision"] = preview(pull).Revision
	post(pull, "refresh", b, 204, false)
	var frozen, units string
	if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT),CAST(units AS TEXT) FROM "Application" a JOIN "Document" d ON a.id=d."applicationId" WHERE d.id='doc-other'`).Scan(&frozen, &units); err != nil || !strings.Contains(frozen, "Latest") || !strings.Contains(units, "Original") || strings.Contains(units, "Replace nothing") {
		t.Fatal("refresh lost tailored wording", err)
	}
	for _, choice := range preview(pull).Choices {
		if choice.Key == "project:sync-project" {
			t.Fatal("unchanged profile still offered")
		}
	}
	d, err := db.Store.GetDocument(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.Store.GetApplication(t.Context(), "app-other", "profile-2")
	if err != nil {
		t.Fatal(err)
	}
	versions, err = db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	writer["Idempotency-Key"] = "restore-draft-before-share"
	restore := map[string]any{"documentId": d.ID, "expectedApplicationRevision": a.UpdatedAt, "expectedDocumentRevision": d.UpdatedAt, "expectedLatestVersionId": versions[0].ID, "change": map[string]string{"operation": "restore", "versionId": beforeSharing}}
	if r := e.request(t, "POST", path("documents/RESUME/changes"), restore, writer); r.Code != 200 {
		t.Fatal("restore", r.Code, r.Body)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "Experience" WHERE "profileId"='profile-2' AND role='Mentor'`).Scan(&shared); err != nil || shared != 2 || len(preview(push).Choices) != 0 {
		t.Fatal("restore removed shared records or enabled duplicate sharing", err)
	}
	db.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-other'`, db.Now)
	for _, op := range []string{entries, push, pull} {
		if r := e.request(t, "GET", path(op), nil, writer); r.Code != 404 {
			t.Fatal("sent copy", op, r.Code)
		}
	}
}
