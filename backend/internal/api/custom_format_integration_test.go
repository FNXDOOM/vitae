//go:build integration

package api

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const formatPath = "/api/mobile/v1/profile/custom-section-format?profileId=profile-2&sectionId=custom-section-foreign"

func TestStandaloneCustomFormat(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	seedCustomSections(t, e)
	db.SeedDocuments()
	before, err := db.Store.GetApplication(t.Context(), "app-other", "profile-2")
	if err != nil {
		t.Fatal(err)
	}
	e.server.config.ProfileCustomSections = true
	for _, method := range []string{"GET", "POST"} {
		if r := e.request(t, method, formatPath, nil, nil); r.Code != 404 {
			t.Fatalf("disabled %s %d", method, r.Code)
		}
	}
	e.server.config.CustomSectionFormat = true
	read, write := bearer(e.issueToken(t, true)), bearer(e.issueToken(t, false))
	db.Exec(`UPDATE "Document" SET units='[{"id":"summary","label":"Summary","text":"Stay","unverified":["Stay"]},{"id":"custom-entry:custom-item-foreign","label":"Old","text":"Hand edited"},{"id":"skills","label":"Skills","text":"After"}]',
		trimmed='[{"kind":"unit","unit":{"id":"custom-inline:custom-section-foreign","label":"Old","text":"Old"},"index":1},{"kind":"bullets","unitId":"custom-entry:custom-item-foreign","label":"Old","lines":["Keep in history"]},{"kind":"bullets","unitId":"summary","label":"Summary","lines":["Other cut"]}]' WHERE id='doc-other'`)
	db.Exec(`UPDATE "CustomItem" SET title=' **One** ',details=' Facts ' WHERE id='custom-item-foreign'`)
	db.Exec(`INSERT INTO "CustomItem"(id,"sectionId",title,"onResumes",sort,"createdAt","updatedAt") VALUES
		('second','custom-section-foreign','Two',true,1,?,?),('hidden','custom-section-foreign','Hidden',false,2,?,?)`, decisionStamp, decisionStamp, decisionStamp, decisionStamp)
	preview := func() map[string]any {
		t.Helper()
		r := e.request(t, "GET", formatPath, nil, write)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Hand edited") {
			t.Fatalf("preview %d %s", r.Code, r.Body)
		}
		return decodeBody[map[string]any](t, r)
	}
	first := preview()
	if first["drafts"] != float64(1) || first["sectionId"] != "custom-section-foreign" || first["profileId"] != "profile-2" {
		t.Fatal(first)
	}
	if r := e.request(t, "GET", strings.Replace(formatPath, "profile-2", "profile-1", 1), nil, write); r.Code != 404 {
		t.Fatal("foreign preview", r.Code)
	}
	write["Idempotency-Key"] = "format-change-first"
	body := map[string]any{"revision": first["revision"], "draftRevision": first["draftRevision"], "title": "Awards", "format": "LINES", "countsAs": "EDUCATION", "confirmDrafts": true}
	post := func(want int, replay bool) {
		t.Helper()
		r := e.request(t, "POST", formatPath, body, write)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("format status %d %s want %d replay %v", r.Code, r.Body, want, replay)
		}
	}
	if r := e.request(t, "POST", formatPath, body, read); r.Code != 403 {
		t.Fatal("read only", r.Code)
	}
	body["confirmDrafts"] = false
	post(400, false)
	body["confirmDrafts"] = true
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if r := e.request(t, "POST", formatPath, `{"confirm\u0044rafts":false,`+string(raw[1:]), write); r.Code != 400 {
		t.Fatal("competing confirmations", r.Code)
	}
	db.Exec(`UPDATE "Document" SET "updatedAt"=? WHERE id='doc-other'`, decisionStamp)
	post(409, false)
	body["draftRevision"] = preview()["draftRevision"]
	db.SeedJob(storetest.JobFixture{ID: "format-job", ApplicationID: "app-other", Key: "format-job", Type: "write-documents", Input: `{}`})
	post(409, false)
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='format-job'`)
	post(204, false)
	post(204, true)
	// A first send reviewed before the format change must not freeze the
	// rewritten résumé behind the user's back.
	if _, err := db.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{ApplicationID: before.ID, ProfileID: "profile-2", ExpectedUpdatedAt: before.UpdatedAt, To: domain.StatusSent, Now: db.Now}); !errors.Is(err, store.ErrConflict) {
		t.Fatal("expected stale send conflict after replacing draft content", err)
	}
	body["title"] = "Different"
	post(409, false)
	resume := func() domain.Document {
		t.Helper()
		doc, err := db.Store.GetDocument(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
		if err != nil {
			t.Fatal(err)
		}
		return doc
	}
	doc := resume()
	if len(doc.Units) != 4 || doc.Units[0].Unverified == nil || doc.Units[1].ID != "custom-line:custom-item-foreign" || doc.Units[1].Label != "One" || doc.Units[1].Text != "**One**" || doc.Units[2].Text != "Two" || doc.Units[3].ID != "skills" || len(doc.Trimmed) != 1 || *doc.Trimmed[0].UnitID != "summary" {
		t.Fatal(doc)
	}
	var versions, baseline int
	// Keep ver-other, the hand-edited baseline and one confirmed rewrite.
	if err := db.DB.QueryRow(`SELECT COUNT(*),COUNT(CASE WHEN CAST(units AS TEXT) LIKE '%Hand edited%' AND CAST(state AS TEXT) LIKE '%Keep in history%' THEN 1 END) FROM "DocumentVersion" WHERE "documentId"='doc-other'`).Scan(&versions, &baseline); err != nil || versions != 3 || baseline != 1 {
		t.Fatal("history", err, versions, baseline)
	}
	for _, format := range []string{"INLINE", "ENTRIES"} {
		next := preview()
		write["Idempotency-Key"] = "format-change-" + format
		body["revision"], body["draftRevision"], body["format"] = next["revision"], next["draftRevision"], format
		post(204, false)
		got := resume().Units
		if format == "INLINE" && (len(got) != 3 || got[1].Text != "**One**\nTwo") || format == "ENTRIES" && (len(got) != 4 || got[1].Text != "Facts" || got[2].Label != "Two") {
			t.Fatal(got)
		}
	}
	db.Exec(`UPDATE "CustomItem" SET "onResumes"=false WHERE "sectionId"='custom-section-foreign'`)
	empty := preview()
	write["Idempotency-Key"] = "format-change-empty"
	body["revision"], body["draftRevision"], body["format"] = empty["revision"], empty["draftRevision"], "LINES"
	post(204, false)
	if got := resume().Units; len(got) != 2 || got[0].ID != "summary" || got[1].ID != "skills" {
		t.Fatal("empty replacement", got)
	}
}

func TestStandaloneCustomFormatConcurrent(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.ProfileCustomSections = true
	e.server.config.CustomSectionFormat = true
	seedCustomSections(t, e)
	db := e.database
	db.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES ('format-resume','app-other','RESUME','[{"id":"custom-entry:custom-item-foreign","label":"Original","text":"My edit"}]',?)`, decisionStamp)
	writers := []map[string]string{bearer(e.issueToken(t, false)), bearer(e.issueToken(t, false))}
	p := decodeBody[domain.CustomFormatPreview](t, e.request(t, "GET", formatPath, nil, writers[0]))
	edit := map[string]any{"revision": p.Revision, "draftRevision": p.DraftRevision, "title": "Shared", "countsAs": "EDUCATION", "format": "INLINE", "confirmDrafts": true}
	start := make(chan struct{})
	results := make(chan int, 2)
	for _, writer := range writers {
		writer["Idempotency-Key"] = "same-key-distinct-devices"
		go func() { <-start; results <- e.request(t, "POST", formatPath, edit, writer).Code }()
	}
	close(start)
	first, second := <-results, <-results
	if !(first == 204 && second == 409 || first == 409 && second == 204) {
		t.Fatal(first, second)
	}
	var count int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "DocumentVersion" WHERE "documentId"='format-resume'`).Scan(&count); err != nil || count != 2 {
		t.Fatal(err, count)
	}
	db.Exec(`UPDATE "Document" SET trimmed='[{"kind":"unknown"}]' WHERE id='format-resume'`)
	if r := e.request(t, "GET", formatPath, nil, writers[0]); r.Code != 409 {
		t.Fatal("invalid cuts", r.Code)
	}
	db.Exec(`UPDATE "Document" SET trimmed=NULL,units='[{"id":"custom-inline:custom-section-foreign","label":"Shared","text":"One","future":true}]' WHERE id='format-resume'`)
	if r := e.request(t, "GET", formatPath, nil, writers[0]); r.Code != 409 {
		t.Fatal("unrecognized metadata", r.Code)
	}
}

func TestStandaloneCustomFormatAtomic(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.ProfileCustomSections = true
	e.server.config.CustomSectionFormat = true
	db := e.database
	seedCustomSections(t, e)
	writer := bearer(e.issueToken(t, false))
	writer["Idempotency-Key"] = "custom-format-atomic"
	for _, id := range []string{"a", "b", "sent", "frozen", "archived", "pending", "foreign"} {
		db.Exec(`INSERT INTO "Application" (id,"profileId",title,company,role,status,"createdAt","updatedAt") VALUES (?,'profile-2','Role','Company','Role','DRAFT',?,?)`, id, decisionStamp, decisionStamp)
		db.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES (?,?,'RESUME','[{"id":"custom-entry:custom-item-foreign","label":"Old","text":"Hand written"}]',?)`, "format-"+id, id, decisionStamp)
	}
	db.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='sent'`, decisionStamp)
	db.Exec(`UPDATE "Application" SET frozen='{"themes":{}}' WHERE id='frozen'`)
	db.Exec(`UPDATE "Application" SET "archivedAt"=? WHERE id='archived'`, decisionStamp)
	db.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='pending'`)
	db.Exec(`UPDATE "Application" SET "profileId"='profile-1' WHERE id='foreign'`)
	db.Exec(`UPDATE "Document" SET units='[]',trimmed='[{"kind":"unit","unit":{"id":"custom-line:custom-item-foreign","label":"Old","text":"Cut"},"index":0}]' WHERE id='format-b'`)
	p := decodeBody[domain.CustomFormatPreview](t, e.request(t, "GET", formatPath, nil, writer))
	if p.Drafts != 2 {
		t.Fatal(p)
	}
	edit := map[string]any{"revision": p.Revision, "draftRevision": p.DraftRevision, "title": "Awards", "countsAs": "EDUCATION", "format": "INLINE", "confirmDrafts": true}
	db.SeedJob(storetest.JobFixture{ID: "format-last", ApplicationID: "b", Key: "format-last", Type: "refine", Input: `{}`})
	if r := e.request(t, "POST", formatPath, edit, writer); r.Code != 409 {
		t.Fatal(r.Code)
	}
	var ok bool
	if err := db.DB.QueryRow(`SELECT NOT EXISTS(SELECT 1 FROM "DocumentVersion") AND NOT EXISTS(SELECT 1 FROM "MobileRequest" WHERE operation LIKE 'customFormat:%')
		AND (SELECT format FROM "CustomSection" WHERE id='custom-section-foreign')='ENTRIES'
		AND (SELECT CAST(units AS TEXT) FROM "Document" WHERE id='format-a') LIKE '%Hand written%'`).Scan(&ok); err != nil || !ok {
		t.Fatal("partial batch", err)
	}
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='format-last'`)
	if r := e.request(t, "POST", formatPath, edit, writer); r.Code != 204 {
		t.Fatal(r.Code, r.Body.String())
	}
	if err := db.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM "DocumentVersion")=4
		AND (SELECT COUNT(*) FROM "Document" WHERE CAST(units AS TEXT) LIKE '%Hand written%')=5
		AND EXISTS(SELECT 1 FROM "Document" WHERE id='format-b' AND trimmed IS NULL AND CAST(units AS TEXT)='[]')`).Scan(&ok); err != nil || !ok {
		t.Fatal("scope, trim or history", err)
	}
}
