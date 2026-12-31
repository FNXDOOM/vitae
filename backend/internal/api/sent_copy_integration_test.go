//go:build integration

package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const sentFixture = `{"profile":{"basics":{"name":"Saved","headline":"Original","summary":"Private summary"},"experience":[{"id":"1","role":"Designer","company":"Studio","descriptor":"","location":"North","skillIds":[],"bullets":"Original bullets"}]},"edited":[],"added":[],"themes":{"RESUME":{"name":"Stored theme","future":42}},"paper":"LETTER","dateFormat":"NUMERIC","entrySkills":false,"includeReferences":true,"followedBase":true,"extension":{"preserve":"yes"}}`

func TestSentSync(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	c := &e.server.config
	c.GoDocumentWrites, c.SentCopyEdits, c.DraftProfileSync = true, true, true
	const path = "/api/mobile/v1/applications/app-sent/sent-profile-sync?profileId=profile-1"
	for _, method := range []string{"GET", "POST"} {
		if r := e.request(t, method, path, nil, nil); r.Code != 404 {
			t.Fatal("disabled", method, r.Code)
		}
	}
	c.SentProfileSync = true
	token := e.issueToken(t, false)
	writer := bearer(token)
	if r := e.request(t, "POST", path, nil, bearer(e.issueToken(t, true))); r.Code != 403 {
		t.Fatal("reader", r.Code)
	}
	copy := strings.Replace(sentFixture, `"edited":[]`, `"edited":["header"]`, 1)
	copy = strings.Replace(copy, `"experience":`, `"projects":[{"id":"old","name":"Old","link":"","skillIds":[],"bullets":"Original"}],"experience":`, 1)
	copy = strings.Replace(copy, `"headline":"Original"`, `"headline":"Original","address":"Saved address","dob":"1990-01-01","showAge":true`, 1)
	copy = strings.Replace(copy, `"basics":`, `"facts":[{"id":"f","text":"Private fact"}],"references":[{"id":"r","name":"Saved contact","relation":"","company":"","email":"saved@example.invalid","phone":""}],"basics":`, 1)
	db.Exec(`UPDATE "Application" SET frozen=`+db.JSONPlaceholder()+`,sections='{"order":[],"off":["projects"],"future":42}' WHERE id='app-sent'`, copy)
	db.Exec(`UPDATE "Document" SET units='[{"id":"project:old","label":"Old","text":"Tailored","unverified":["Check"],"serves":[]}]',trimmed='[{"kind":"unit","index":0,"unit":{"id":"project:cut","label":"Cut","text":"Omitted"}}]' WHERE id='doc-resume'`)
	db.Exec(`INSERT INTO "Project"(id,"profileId",name,bullets,"updatedAt") VALUES ('old','profile-1','Old','Discard',?),('cut','profile-1','Cut','Omitted',?),('new','profile-1','New','Imported',?)`, db.Now, db.Now, db.Now)
	preview := func() domain.DraftSectionChoices {
		t.Helper()
		r := e.request(t, "GET", path, nil, writer)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Tailored") || strings.Contains(r.Body.String(), "Omitted") || strings.Contains(r.Body.String(), "Private fact") || strings.Contains(r.Body.String(), "saved@example.invalid") {
			t.Fatal("preview", r.Code, r.Body)
		}
		return decodeBody[domain.DraftSectionChoices](t, r)
	}
	p := preview()
	var manual, add bool
	for _, v := range p.Choices {
		if v.Key == "header" && v.Format == "TAKE" && strings.Contains(v.Detail, "Saved copy: Original") {
			manual = true
		}
		if v.Key == "add:project:new" && v.Format == "ADD" {
			add = true
		}
	}
	if !manual || !add {
		t.Fatal(p)
	}
	body := map[string]any{"revision": p.Revision, "confirm": true}
	post := func(key string, status int, replay bool) {
		t.Helper()
		writer["Idempotency-Key"] = "sent-profile-sync-" + key
		r := e.request(t, "POST", path, body, writer)
		if r.Code != status || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatal(key, r.Code, r.Body)
		}
	}
	post("missing", 400, false)
	for _, take := range [][]string{nil, {"header", "header"}, {"add:project:new"}} {
		body["take"] = take
		post("invalid", 400, false)
	}
	db.Exec(`UPDATE "Profile" SET headline='Changed' WHERE id='profile-1'`)
	body["take"] = []string{}
	post("stale", 409, false)
	body["revision"] = preview().Revision
	db.Exec(`UPDATE "Application" SET "followThemeLayout"=NOT COALESCE("followThemeLayout",false) WHERE id='app-sent'`)
	post("layout", 409, false)
	body["revision"] = preview().Revision
	post("keep", 204, false)
	post("keep", 204, true)
	check := func(headline string) {
		t.Helper()
		var raw []byte
		var ok bool
		err := db.DB.QueryRow(`SELECT a.frozen, CAST(a.sections AS TEXT) LIKE '%projects%' AND CAST(a.sections AS TEXT) LIKE '%future%'
			AND CAST(d.units AS TEXT) LIKE '%Tailored%' AND CAST(d.units AS TEXT) LIKE '%Check%' AND CAST(d.units AS TEXT) LIKE '%serves%'
			AND CAST(d.units AS TEXT) LIKE '%Imported%' AND CAST(d.units AS TEXT) NOT LIKE '%Omitted%' AND CAST(d.trimmed AS TEXT) LIKE '%Omitted%'
			AND EXISTS(SELECT 1 FROM "Profile" WHERE id='profile-1' AND headline='Changed')
			FROM "Application" a JOIN "Document" d ON a.id=d."applicationId" WHERE d.id='doc-resume'`).Scan(&raw, &ok)
		var got, want map[string]any
		if err != nil || !ok || json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(copy), &want) != nil {
			t.Fatal("saved state", err)
		}
		profile, original := got["profile"].(map[string]any), want["profile"].(map[string]any)
		for _, field := range []string{"facts", "references"} {
			if !reflect.DeepEqual(profile[field], original[field]) {
				t.Fatal("changed private field", field)
			}
		}
		b := profile["basics"].(map[string]any)
		if b["headline"] != headline || b["address"] != "Saved address" || b["showAge"] != true || b["dob"] != "1990-01-01" || b["summary"] != "Private summary" {
			t.Fatal(b)
		}
		checkDeliverySettings(t, got, want)
	}
	check("Original")
	_, versions, _ := resumeState(t, e)
	body["revision"] = preview().Revision
	body["take"] = []string{"header"}
	post("replace", 204, false)
	check("Changed")
	if len(preview().Choices) != 0 {
		t.Fatal("repeat sync offered")
	}
	_, _, restore := resumeState(t, e)
	restore["change"] = map[string]string{"operation": "restore", "versionId": versions[0].ID}
	if r := postResume(t, e, token, "restore-sent-sync", restore); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	check("Original")
}

func TestSentTransfers(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	c := &e.server.config
	c.GoDocumentWrites, c.SentCopyEdits = true, true
	const add = "sent-entries"
	const pull = "sent-profile-pull"
	const push = "sent-profile-push"
	path := func(op string) string { return "/api/mobile/v1/applications/app-sent/" + op + "?profileId=profile-1" }
	for _, op := range []string{add, pull, push} {
		for _, m := range []string{"GET", "POST"} {
			if r := e.request(t, m, path(op), nil, nil); r.Code != 404 {
				t.Fatal("disabled", op, r.Code)
			}
		}
	}
	c.SentEntries, c.SentProfilePull, c.SentProfilePush = true, true, true
	const layout = `{"order":[],"off":["publications","projects"],"extension":42}`
	db.Exec(`UPDATE "Application" SET frozen=`+db.JSONPlaceholder()+`,sections=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, sentFixture, layout)
	db.Exec(`INSERT INTO "Project"(id,"profileId",name,bullets,"updatedAt") VALUES ('sent-project','profile-1','Workshop','Original wording',?),('unrelated','profile-2','Foreign','Secret',?)`, db.Now, db.Now)
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	preview := func(op string) domain.DraftSectionChoices {
		t.Helper()
		r := e.request(t, "GET", path(op), nil, writer)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Secret") {
			t.Fatal(op, r.Code, r.Body)
		}
		return decodeBody[domain.DraftSectionChoices](t, r)
	}
	post := func(op, key string, b map[string]any, code int, replay bool) {
		t.Helper()
		writer["Idempotency-Key"] = "sent-transfer-" + key
		r := e.request(t, "POST", path(op), b, writer)
		if r.Code != code || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatal(op, key, r.Code, r.Body)
		}
		var frozen, sections []byte
		if err := db.DB.QueryRow(`SELECT frozen,sections FROM "Application" WHERE id='app-sent' AND "sentAt" IS NOT NULL AND status='SCREENING'`).Scan(&frozen, &sections); err != nil {
			t.Fatal(op, err)
		}
		var got, want map[string]any
		var actualLayout, expectedLayout map[string]any
		if json.Unmarshal(frozen, &got) != nil || json.Unmarshal([]byte(sentFixture), &want) != nil ||
			json.Unmarshal(sections, &actualLayout) != nil || json.Unmarshal([]byte(layout), &expectedLayout) != nil {
			t.Fatal(op, "invalid saved copy")
		}
		checkDeliverySettings(t, got, want)
		if !reflect.DeepEqual(actualLayout, expectedLayout) {
			t.Fatal(op, "changed layout", actualLayout)
		}
	}
	b := map[string]any{"revision": preview(add).Revision, "confirm": true, "section": "publications", "entry": map[string]string{"citation": "Private report", "link": ""}}
	post(add, "publication", b, 204, false)
	post(add, "publication", b, 204, true)
	p := preview(push)
	if len(p.Choices) != 1 || p.Choices[0].Detail != "Private report" {
		t.Fatal("private entry", p)
	}
	b = map[string]any{"revision": p.Revision, "confirm": true, "unitId": p.Choices[0].Key}
	post(push, "publication", b, 400, false)
	b["share"] = true
	if r := e.request(t, "POST", path(push), b, reader); r.Code != 403 {
		t.Fatal("reader", r.Code)
	}
	post(push, "share-report", b, 204, false)
	post(push, "share-report", b, 204, true)
	if len(preview(push).Choices) != 0 {
		t.Fatal("duplicate export")
	}
	b = map[string]any{"revision": preview(pull).Revision, "confirm": true, "unitId": "project:sent-project"}
	db.Exec(`UPDATE "Project" SET name='Changed' WHERE id='sent-project'`)
	post(pull, "project", b, 409, false)
	b["revision"] = preview(pull).Revision
	post(pull, "project", b, 204, false)
	db.Exec(`UPDATE "Project" SET name='Latest',bullets='Never replace' WHERE id='sent-project'`)
	b["revision"] = preview(pull).Revision
	post(pull, "refresh", b, 204, false)
	var ok bool
	if err := db.DB.QueryRow(`SELECT CAST(a.frozen AS TEXT) LIKE '%Latest%'
		AND CAST(d.units AS TEXT) LIKE '%Original wording%' AND CAST(d.units AS TEXT) NOT LIKE '%Never replace%'
		AND (SELECT COUNT(*) FROM "Publication" WHERE "profileId"='profile-1' AND citation='Private report')=1
		FROM "Application" a JOIN "Document" d ON d."applicationId"=a.id WHERE d.id='doc-resume'`).Scan(&ok); err != nil || !ok {
		t.Fatal("sent settings, wording or sharing", err)
	}
}

func checkDeliverySettings(t *testing.T, got, want map[string]any) {
	t.Helper()
	for _, k := range []string{"profile", "edited", "added"} {
		delete(got, k)
		delete(want, k)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("changed frozen settings", got)
	}
}

func TestSentCopy(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	const base = "/api/mobile/v1/applications/app-sent/"
	const query = "?profileId=profile-1"
	const header = base + "sent-header" + query
	const details = base + "sent-entry-details" + query
	for _, path := range []string{header, details} {
		for _, method := range []string{"GET", "POST"} {
			if r := e.request(t, method, path, nil, nil); r.Code != 404 {
				t.Fatal("disabled", r.Code)
			}
		}
	}
	c := &e.server.config
	c.GoDocumentWrites, c.SentCopyEdits, c.DraftSections, c.DraftHeader, c.DraftEntryDetails = true, true, true, true, true
	token := e.issueToken(t, false)
	writer, reader := bearer(token), bearer(e.issueToken(t, true))
	for _, path := range []string{base + "draft-header" + query, base + "draft-entry-details" + query, base + "sent-header?profileId=profile-2", "/api/mobile/v1/applications/app-other/sent-header?profileId=profile-2"} {
		if r := e.request(t, "GET", path, nil, writer); r.Code != 404 {
			t.Fatal(path, r.Code)
		}
	}
	setCopy := func(raw string) {
		db.Exec(`UPDATE "Application" SET frozen=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, raw)
	}
	for _, raw := range []string{`{"profile":{"basics":{}}}`, strings.Replace(sentFixture, `"LETTER"`, `"invalid"`, 1)} {
		setCopy(raw)
		if r := e.request(t, "GET", header, nil, writer); r.Code != 409 {
			t.Fatal("unsafe snapshot", r.Code, r.Body)
		}
	}
	setCopy(sentFixture)
	db.Exec(`UPDATE "Application" SET sections='{"order":[],"off":[],"skillsOf":{"experience:1":["go"]},"future":42}',"showPhoto"=false,"followThemeLayout"=true WHERE id='app-sent'`)
	preview := func(path string) map[string]any {
		t.Helper()
		r := e.request(t, "GET", path, nil, writer)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Private summary") || strings.Contains(r.Body.String(), "Original bullets") || strings.Contains(r.Body.String(), "profileHeader") {
			t.Fatal("preview", r.Code, r.Body)
		}
		return decodeBody[map[string]any](t, r)
	}
	post := func(path, key string, body map[string]any, code int, replayed bool) {
		t.Helper()
		writer["Idempotency-Key"] = key
		r := e.request(t, "POST", path, body, writer)
		if r.Code != code || (r.Header().Get("Idempotency-Replayed") == "true") != replayed {
			t.Fatal(key, r.Code, r.Body)
		}
	}
	check := func(headline, role string) {
		t.Helper()
		var raw []byte
		var unchanged bool
		err := db.DB.QueryRow(`SELECT frozen,"sentAt" IS NOT NULL AND status='SCREENING' AND "showPhoto"=false AND "followThemeLayout"=true AND CAST(sections AS TEXT) LIKE '%future%' AND CAST(sections AS TEXT) LIKE '%experience:1%' AND EXISTS(SELECT 1 FROM "Profile" WHERE id='profile-1' AND headline='Product designer') AND EXISTS(SELECT 1 FROM "Document" WHERE id='doc-resume' AND CAST(units AS TEXT) LIKE '%Led Go projects%' AND CAST(units AS TEXT) LIKE '%Check%' AND CAST(trimmed AS TEXT) LIKE '%Old bullet%') FROM "Application" WHERE id='app-sent'`).Scan(&raw, &unchanged)
		var got, want map[string]any
		if err != nil || !unchanged || json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(sentFixture), &want) != nil {
			t.Fatal("delivery state", err)
		}
		p := got["profile"].(map[string]any)
		if p["basics"].(map[string]any)["headline"] != headline || p["experience"].([]any)[0].(map[string]any)["role"] != role {
			t.Fatal("wrong copy")
		}
		checkDeliverySettings(t, got, want)
	}
	h := preview(header)
	fields := h["header"].(map[string]any)
	fields["headline"] = "Corrected"
	body := map[string]any{"revision": h["revision"], "confirm": true, "header": fields}
	reader["Idempotency-Key"] = "readonly-sent-header"
	if r := e.request(t, "POST", header, body, reader); r.Code != 403 {
		t.Fatal("reader", r.Code)
	}
	post(header, "reject-sent-refresh", map[string]any{"revision": h["revision"], "confirm": true, "useProfile": true}, 400, false)
	setCopy(strings.Replace(sentFixture, "LETTER", "A4", 1))
	post(header, "stale-sent-preview", body, 409, false)
	setCopy(sentFixture)
	db.SeedJob(storetest.JobFixture{ID: "sent-writer", ApplicationID: "app-sent", Key: "sent-writer", Type: "refine", Input: `{}`})
	post(header, "correct-sent-header", body, 409, false)
	check("Original", "Designer")
	db.Exec(`DELETE FROM "Job" WHERE id='sent-writer'`)
	post(header, "correct-sent-header", body, 204, false)
	post(header, "correct-sent-header", body, 204, true)
	check("Corrected", "Designer")
	_, versions, _ := resumeState(t, e)
	p := preview(details)
	entry := p["choices"].([]any)[0].(map[string]any)["fields"].(map[string]any)
	entry["role"] = "Lead"
	edit := map[string]any{"revision": p["revision"], "confirm": true, "entry": entry, "unitId": "experience:1"}
	c.DraftEntrySkills = true
	edit["skills"], edit["skillsRevision"] = []string{}, p["revision"]
	post(details, "reject-sent-layout", edit, 400, false)
	delete(edit, "skills")
	delete(edit, "skillsRevision")
	post(details, "correct-sent-details", edit, 204, false)
	post(details, "correct-sent-details", edit, 204, true)
	check("Corrected", "Lead")
	_, _, restore := resumeState(t, e)
	restore["change"] = map[string]string{"operation": "restore", "versionId": versions[0].ID}
	if r := postResume(t, e, token, "restore-sent-details", restore); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	check("Corrected", "Designer")
	db.Exec(`UPDATE "Application" SET "archivedAt"=? WHERE id='app-sent'`, db.Now)
	post(header, "correct-sent-header", body, 404, false)
}
