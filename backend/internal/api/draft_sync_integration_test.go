//go:build integration

package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestDraftSync(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	const skills = "draft-entry-skills"
	const sync = "draft-profile-sync"
	path := func(op string) string { return "/api/mobile/v1/applications/app-other/" + op + "?profileId=profile-2" }
	for _, op := range []string{skills, sync} {
		for _, m := range []string{"GET", "POST"} {
			if e.request(t, m, path(op), nil, nil).Code != 404 {
				t.Fatal("disabled", op)
			}
		}
	}
	c := &e.server.config
	c.DraftSections, c.GoDocumentWrites = true, true
	c.DraftEntrySkills, c.DraftProfileSync = true, true
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	db.Exec(`INSERT INTO "Project"(id,"profileId",name,bullets,"updatedAt") VALUES ('first','profile-2','Original','Baseline',?),('cut','profile-2','Cut','Omitted',?)`, db.Now, db.Now)
	db.Exec(`INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt") VALUES ('a','profile-2','Writing','',0,?),('b','profile-2','Editing','',1,?)`, db.Now, db.Now)
	db.Exec(`INSERT INTO "ProjectSkill" ("projectId","skillId") VALUES ('first','a'),('first','b')`)
	db.Exec(`UPDATE "Document" SET units='[{"id":"project:first","label":"Original project","text":"Tailored","unverified":["Check"],"serves":[]}]',trimmed='[{"kind":"unit","index":0,"unit":{"id":"project:cut","label":"Cut","text":"Omitted"}}]' WHERE id='doc-other'`)
	db.Exec(`UPDATE "Profile" SET settings='{"resumeSections":"{\"order\":[],\"extra\":42,\"skillsOf\":{\"project:other\":[]}}"}' WHERE id='profile-2'`)
	preview := func(op string) domain.DraftSectionChoices {
		t.Helper()
		r := e.request(t, "GET", path(op), nil, writer)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Tailored") || strings.Contains(r.Body.String(), "Omitted") {
			t.Fatal(op, r.Code, r.Body)
		}
		return decodeBody[domain.DraftSectionChoices](t, r)
	}
	post := func(op, key string, body map[string]any, status int) {
		t.Helper()
		writer["Idempotency-Key"] = "draft-sync-test-" + key
		if r := e.request(t, "POST", path(op), body, writer); r.Code != status {
			t.Fatal(op, key, r.Code, r.Body)
		}
	}
	for _, op := range []string{skills, sync} {
		if e.request(t, "GET", strings.Replace(path(op), "profile-2", "profile-1", 1), nil, writer).Code != 404 {
			t.Fatal("foreign profile")
		}
		if e.request(t, "POST", path(op), nil, reader).Code != 403 {
			t.Fatal("read only")
		}
	}
	p := preview(skills)
	if len(p.Choices) != 1 {
		t.Fatal(p)
	}
	var original []string
	if json.Unmarshal(p.Choices[0].Fields["selected"], &original) != nil || len(original) != 2 {
		t.Fatal(p)
	}
	body := map[string]any{"revision": p.Revision, "confirm": true, "unitId": "project:first", "skills": []string{"foreign"}}
	post(skills, "order", body, 400)
	body["skills"] = nil
	post(skills, "order", body, 400)
	body["skills"] = []string{"a", "a"}
	post(skills, "order", body, 400)
	for i, list := range [][]string{{original[1], original[0]}, {}, original} {
		body["revision"] = preview(skills).Revision
		body["skills"] = list
		key := []string{"order", "none", "reset"}[i]
		post(skills, key, body, 204)
		post(skills, key, body, 204)
		var layout string
		if err := db.DB.QueryRow(`SELECT CAST(sections AS TEXT) FROM "Application" WHERE id='app-other' AND frozen IS NULL`).Scan(&layout); err != nil || !strings.Contains(layout, "extra") || !strings.Contains(layout, "project:other") || strings.Contains(layout, "project:first") != (i != 2) {
			t.Fatal("layout", layout, err)
		}
		got := preview(skills).Choices[0].Fields["selected"]
		expected, _ := json.Marshal(list)
		if string(got) != string(expected) {
			t.Fatal(string(got), string(expected))
		}
	}
	if len(preview(sync).Choices) != 0 {
		t.Fatal("unnecessary sync")
	}
	// An unchanged title submitted with a different skill order must not
	// create an owned profile or a manual title mark.
	c.DraftEntryDetails = true
	const details = "draft-entry-details"
	for i, selection := range [][]string{{original[0]}, original} {
		detail := preview(details)
		combined := map[string]any{"revision": detail.Revision, "unitId": "project:first", "confirm": true, "entry": detail.Choices[0].Fields, "skillsRevision": preview(skills).Revision, "skills": selection}
		post(details, []string{"only-skills", "only-reset"}[i], combined, 204)
		var follows bool
		if err := db.DB.QueryRow(`SELECT frozen IS NULL FROM "Application" WHERE id='app-other'`).Scan(&follows); err != nil || !follows {
			t.Fatal("skill edit detached profile", err)
		}
		want, _ := json.Marshal(selection)
		if got := preview(skills).Choices[0].Fields["selected"]; string(got) != string(want) {
			t.Fatal("incorrect selected skills")
		}
	}
	db.Exec(`INSERT INTO "Project"(id,"profileId",name,bullets,"updatedAt") VALUES ('new','profile-2','New','New wording',?)`, db.Now)
	p = preview(sync)
	b := map[string]any{"revision": p.Revision, "confirm": true, "take": []string{}}
	db.Exec(`UPDATE "Project" SET name='Latest' WHERE id='new'`)
	post(sync, "follow", b, 409)
	b["revision"] = preview(sync).Revision
	db.SeedJob(storetest.JobFixture{ID: "sync-writer", ApplicationID: "app-other", Key: "batch", Type: "write-documents", Input: `{}`})
	post(sync, "follow", b, 409)
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='sync-writer'`)
	post(sync, "follow", b, 204)
	post(sync, "follow", b, 204)
	var ok bool
	if err := db.DB.QueryRow(`SELECT frozen IS NULL AND CAST(units AS TEXT) LIKE '%New wording%' AND CAST(units AS TEXT) LIKE '%Tailored%' AND CAST(units AS TEXT) LIKE '%Check%' AND CAST(units AS TEXT) NOT LIKE '%project:cut%' AND CAST(trimmed AS TEXT) LIKE '%project:cut%' FROM "Application" a JOIN "Document" d ON a.id=d."applicationId" WHERE d.id='doc-other'`).Scan(&ok); err != nil || !ok {
		t.Fatal("following draft", err)
	}
	db.Exec(`UPDATE "Application" SET frozen='{"profile":{"basics":{"headline":"Mine"},"projects":[{"id":"first","name":"Manual","bullets":"Old"},{"id":"new","name":"Outdated"},{"id":"gone","name":"Deleted"}]},"edited":["header","project:first"],"added":[]}' WHERE id='app-other'`)
	db.Exec(`UPDATE "Profile" SET headline='Shared' WHERE id='profile-2'`)
	p = preview(sync)
	b["revision"] = p.Revision
	b["take"] = []string{"project:new"}
	post(sync, "merge", b, 400)
	b["take"] = []string{"header"}
	post(sync, "merge", b, 204)
	check := func(contains, absent string) {
		t.Helper()
		var raw string
		if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) FROM "Application" WHERE id='app-other'`).Scan(&raw); err != nil || !strings.Contains(raw, "Shared") || !strings.Contains(raw, "Deleted") || !strings.Contains(raw, "Latest") || !strings.Contains(raw, contains) || strings.Contains(raw, absent) {
			t.Fatal(raw, err)
		}
	}
	check("Manual", "Mine")
	b["revision"] = preview(sync).Revision
	b["take"] = []string{"project:first"}
	post(sync, "take", b, 204)
	check("Original", "Manual")
	if len(preview(sync).Choices) != 0 {
		t.Fatal("repeat sync", preview(sync))
	}
	restore := func(key string, index int) {
		t.Helper()
		d, err := db.Store.GetDocument(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
		if err != nil {
			t.Fatal(err)
		}
		a, err := db.Store.GetApplication(t.Context(), "app-other", "profile-2")
		if err != nil {
			t.Fatal(err)
		}
		h, err := db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
		if err != nil || len(h) <= index {
			t.Fatal("missing versions", err)
		}
		writer["Idempotency-Key"] = "restore-draft-sync-" + key
		change := map[string]any{"documentId": d.ID, "expectedApplicationRevision": a.UpdatedAt, "expectedDocumentRevision": d.UpdatedAt, "expectedLatestVersionId": h[0].ID, "change": map[string]string{"operation": "restore", "versionId": h[index].ID}}
		if r := e.request(t, "POST", path("documents/RESUME/changes"), change, writer); r.Code != 200 {
			t.Fatal("restore", r.Code, r.Body)
		}
	}
	body["revision"] = preview(skills).Revision
	body["skills"] = []string{}
	post(skills, "hide-private", body, 204)
	restore("skills", 1)
	want, _ := json.Marshal(original)
	if got := preview(skills).Choices[0].Fields["selected"]; string(got) != string(want) {
		t.Fatal("skill restoration lost original order")
	}
	check("Original", "Manual")
	// Restore the manual title from before the last sync, past the two
	// subsequent skills-only history entries.
	restore("manual", 3)
	check("Manual", "Original")
	if err := db.DB.QueryRow(`SELECT COUNT(*)=2 FROM "ProjectSkill" WHERE "projectId"='first'`).Scan(&ok); err != nil || !ok {
		t.Fatal("shared links changed", err)
	}
	db.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-other'`, db.Now)
	for _, op := range []string{skills, sync} {
		if e.request(t, "GET", path(op), nil, writer).Code != 404 {
			t.Fatal("sent", op)
		}
	}
}
