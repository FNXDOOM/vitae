//go:build integration

package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestStandaloneResumeSections(t *testing.T) {
	e := standaloneAPI(t)
	const path = "/api/mobile/v1/profile/resume-sections?profileId=profile-1"
	const custom = "custom:custom-section-original"
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	if e.request(t, "GET", path, nil, nil).Code != 404 || e.request(t, "POST", path, nil, nil).Code != 404 {
		t.Fatal("sections enabled by default")
	}
	e.server.config.ResumeSections = true
	seedCustomSections(t, e)
	e.database.Exec(`UPDATE "Profile" SET summary='Local summary', settings='{"other":"ok","resumeSections":"{\"order\":[\"basics\",\"summary\",\"custom:gone\",\"custom:custom-section-original\",\"facts\"],\"skillsOf\":{\"project:x\":[\"s\"]},\"off\":[\"custom:gone\"],\"extra\":true}"}' WHERE id='profile-1'`)
	read := func() domain.ResumeSections {
		t.Helper()
		r := e.request(t, "GET", path, nil, reader)
		if r.Code != 200 || strings.Contains(r.Body.String(), "gone") || strings.Contains(r.Body.String(), "Local summary") || strings.Contains(r.Body.String(), "foreign") {
			t.Fatalf("bad projection: %s", r.Body)
		}
		return decodeBody[domain.ResumeSections](t, r)
	}
	post := func(body any, want int, replay bool) {
		t.Helper()
		r := e.request(t, "POST", path, body, writer)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("post %v: %d %s", body, r.Code, r.Body)
		}
	}
	initial := read()
	if len(initial.Rows) != 2 || initial.Rows[0].Key != "summary" || initial.Rows[1].Key != custom || !initial.EntrySkills {
		t.Fatalf("rows: %+v", initial)
	}
	body := map[string]any{"revision": initial.Revision, "action": "UP", "section": custom}
	writer["Idempotency-Key"] = "section-operation-1"
	post(`{"revision":"`+initial.Revision+`","action":"LABEL","act\u0069on":"ADDRESS"}`, 400, false)
	if e.request(t, "POST", path, body, reader).Code != 403 {
		t.Fatal("read-only write")
	}
	for _, bad := range []map[string]any{
		{"action": "UP", "section": "summary"}, {"action": "HIDE", "section": "custom:custom-section-foreign"},
		{"action": "TITLE", "section": custom, "title": "bad"}, {"action": "TITLE", "section": "summary", "title": nil},
		{"action": "TITLE", "section": "summary", "title": strings.Repeat("😀", 101)}, {"action": "ADDRESS", "section": "summary"},
	} {
		bad["revision"] = initial.Revision
		post(bad, 400, false)
	}
	post(body, 204, false)
	post(body, 204, true)
	writer["Idempotency-Key"] = "section-operation-2"
	post(body, 409, false)
	moved := read()
	if moved.Rows[0].Key != custom {
		t.Fatal("section did not move")
	}
	e.database.Exec(`UPDATE "CustomSection" SET title='Changed' WHERE id='custom-section-original'`)
	body["revision"] = moved.Revision
	post(body, 409, false)
	post(map[string]any{"revision": read().Revision, "action": "TITLE", "section": "summary", "title": "  About <me>  "}, 204, false)
	writer["Idempotency-Key"] = "section-operation-3"
	post(map[string]any{"revision": read().Revision, "action": "HIDE", "section": custom}, 204, false)
	writer["Idempotency-Key"] = "section-operation-4"
	post(map[string]any{"revision": read().Revision, "action": "HIDE_SKILLS"}, 204, false)
	writer["Idempotency-Key"] = "section-operation-5"
	post(map[string]any{"revision": read().Revision, "action": "ADDRESS"}, 204, false)
	final := read()
	if !final.Rows[0].Hidden || final.Rows[1].Title != "About <me>" || final.EntrySkills || !final.Addresses {
		t.Fatalf("saved: %+v", final)
	}
	var raw string
	if err := e.database.DB.QueryRow(`SELECT settings FROM "Profile" WHERE id='profile-1'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var prefs map[string]string
	if json.Unmarshal([]byte(raw), &prefs) != nil || prefs["other"] != "ok" {
		t.Fatal("lost preferences")
	}
	layout := prefs["resumeSections"]
	for _, part := range []string{`"extra":true`, `"skillsOf":{"project:x":["s"]}`, `"basics","custom:custom-section-original","experience"`, `"languages","custom:gone","summary","facts"`, `"off":["custom:gone","custom:custom-section-original"]`} {
		if !strings.Contains(layout, part) {
			t.Fatalf("lost %s in %s", part, layout)
		}
	}
	e.server.config.PDFRead, e.server.config.BasePDF = true, true
	if err := WithPDFHTMLRenderer(func(_ context.Context, html []byte) ([]byte, error) {
		if !strings.Contains(string(html), "About &lt;me&gt;") || strings.Contains(string(html), "Original custom item") {
			t.Fatal("base PDF ignored layout")
		}
		return []byte("%PDF-1.7\n/Type /Page\n%%EOF"), nil
	})(e.server); err != nil {
		t.Fatal(err)
	}
	if r := e.request(t, "GET", "/api/mobile/v1/profile/resume.pdf?profileId=profile-1", nil, reader); r.Code != 200 {
		t.Fatalf("PDF: %d", r.Code)
	}
	writer["Idempotency-Key"] = "section-operation-6"
	post(map[string]any{"revision": final.Revision, "action": "SHOW", "section": custom}, 204, false)
	if read().Rows[0].Hidden {
		t.Fatal("section still hidden")
	}
	writer["Idempotency-Key"] = "section-operation-7"
	post(map[string]any{"revision": read().Revision, "action": "TITLE", "section": "summary", "title": strings.Repeat("😀", 100)}, 204, false)
	if read().Rows[1].Title != strings.Repeat("😀", 100) {
		t.Fatal("lost astral characters")
	}
}
