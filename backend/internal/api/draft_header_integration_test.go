//go:build integration

package api

import (
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestDraftHeader(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	const path = "/api/mobile/v1/applications/app-other/draft-header?profileId=profile-2"
	for _, method := range []string{"GET", "POST"} {
		if e.request(t, method, path, nil, nil).Code != 404 {
			t.Fatal("disabled header")
		}
	}
	c := &e.server.config
	c.DraftHeader = true
	c.DraftSections, c.GoDocumentWrites = true, true
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	if e.request(t, "GET", strings.Replace(path, "profile-2", "profile-1", 1), nil, writer).Code != 404 {
		t.Fatal("wrong profile")
	}
	db.Exec(`UPDATE "Profile" SET headline='Shared',summary='Private summary' WHERE id='profile-2'`)
	preview := func() map[string]any {
		t.Helper()
		r := e.request(t, "GET", path, nil, writer)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Private summary") || strings.Contains(r.Body.String(), `"dob"`) {
			t.Fatal("preview", r.Code, r.Body)
		}
		return decodeBody[map[string]any](t, r)
	}
	p := preview()
	h := p["header"].(map[string]any)
	if h["headline"] != "Shared" || p["profileHeader"] != nil {
		t.Fatal("unexpected initial header", p)
	}
	h["headline"] = "Draft only"
	h["links"] = []any{map[string]string{"label": "", "url": " https://github.com/example "}, map[string]string{"label": "Dropped", "url": " "}}
	body := map[string]any{"revision": p["revision"], "confirm": true, "header": h}
	writer["Idempotency-Key"] = "private-header-change"
	reader["Idempotency-Key"] = "private-header-reader"
	if e.request(t, "POST", path, body, reader).Code != 403 {
		t.Fatal("read-only edit")
	}
	post := func(code int) {
		t.Helper()
		if r := e.request(t, "POST", path, body, writer); r.Code != code {
			t.Fatal(r.Code, r.Body)
		}
	}
	h["summary"] = "disallowed"
	post(400)
	delete(h, "summary")
	h["phone"] = nil
	post(400)
	h["phone"] = strings.Repeat("😀", 31)
	post(400)
	h["phone"] = "123"
	body["useProfile"] = true
	post(400)
	delete(body, "useProfile")
	body["confirm"] = false
	post(400)
	body["confirm"] = true
	db.SeedJob(storetest.JobFixture{ID: "header-writer", ApplicationID: "app-other", Key: "batch", Type: "write-documents", Input: `{}`})
	post(409)
	db.Exec(`UPDATE "Job" SET status='DONE' WHERE id='header-writer'`)
	post(204)
	post(204)
	versions, err := db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil || len(versions) < 2 {
		t.Fatal("header history", err)
	}
	privateID := versions[0].ID
	h["phone"] = "456"
	post(409)
	p = preview()
	header := p["header"].(map[string]any)
	links := header["links"].([]any)
	if len(links) != 1 || links[0].(map[string]any)["label"] != "GitHub" || header["headline"] != "Draft only" || p["profileHeader"].(map[string]any)["headline"] != "Shared" {
		t.Fatal(p)
	}
	writer["Idempotency-Key"] = "refresh-header-change"
	body = map[string]any{"revision": p["revision"], "confirm": true, "useProfile": true}
	db.Exec(`UPDATE "Profile" SET headline='Updated',summary='Different' WHERE id='profile-2'`)
	post(409)
	body["revision"] = preview()["revision"]
	post(204)
	post(204)
	p = preview()
	if p["profileHeader"] != nil || p["header"].(map[string]any)["headline"] != "Updated" {
		t.Fatal(p)
	}
	var frozen string
	if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) FROM "Application" WHERE id='app-other'`).Scan(&frozen); err != nil || !strings.Contains(frozen, "Private summary") || strings.Contains(frozen, `"header"`) {
		t.Fatal("lost private snapshot or edit mark", err)
	}
	d, err := db.Store.GetDocument(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil {
		t.Fatal(err)
	}
	a, err := db.Store.GetApplication(t.Context(), "app-other", "profile-2")
	if err != nil {
		t.Fatal(err)
	}
	latest, err := db.Store.ListDocumentVersions(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
	if err != nil || len(latest) != len(versions)+1 {
		t.Fatal("unexpected version count", err)
	}
	writer["Idempotency-Key"] = "restore-private-header"
	restore := map[string]any{"documentId": d.ID, "expectedApplicationRevision": a.UpdatedAt, "expectedDocumentRevision": d.UpdatedAt, "expectedLatestVersionId": latest[0].ID, "change": map[string]string{"operation": "restore", "versionId": privateID}}
	if r := e.request(t, "POST", strings.Replace(path, "draft-header", "documents/RESUME/changes", 1), restore, writer); r.Code != 200 {
		t.Fatal("restore", r.Code, r.Body)
	}
	p = preview()
	if p["header"].(map[string]any)["headline"] != "Draft only" || p["profileHeader"].(map[string]any)["headline"] != "Updated" {
		t.Fatal("restore affected shared profile", p)
	}
	db.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-other'`, db.Now)
	post(404)
}
