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

func TestSentLayout(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	c := &e.server.config
	const path = "/api/mobile/v1/applications/app-sent/sent-sections?profileId=profile-1"
	for _, flags := range [][3]bool{
		{false, false, false},
		{false, true, true},
		{true, false, true},
		{true, true, false},
	} {
		c.GoDocumentWrites, c.SentCopyEdits, c.SentSections = flags[0], flags[1], flags[2]
		for _, method := range []string{"GET", "POST"} {
			if r := e.request(t, method, path, nil, nil); r.Code != 404 {
				t.Fatal("disabled", flags, method, r.Code)
			}
		}
		if e.server.capabilities(domain.Identity{})["documents.sentCopy.sections"] {
			t.Fatal("disabled capability", flags)
		}
	}
	c.GoDocumentWrites, c.SentCopyEdits, c.SentSections = true, true, true
	if !e.server.capabilities(domain.Identity{})["documents.sentCopy.sections"] ||
		e.server.capabilities(domain.Identity{ReadOnly: true})["documents.sentCopy.sections"] {
		t.Fatal("sent sections capability")
	}

	const layout = `{"order":["summary","experience","volunteering","projects","education","certifications","publications","references","skills","languages"],"off":["languages"],"titles":{"summary":"Saved"},"entrySkills":true,"withReferences":true,"skillsOf":{"experience:1":["go"]},"future":{"keep":true}}`
	db.Exec(`UPDATE "Application" SET frozen=`+db.JSONPlaceholder()+`,sections=`+db.JSONPlaceholder()+`,"sentAt"=? WHERE id='app-sent'`, sentFixture, layout, decisionStamp)
	token := e.issueToken(t, false)
	writer, reader := bearer(token), bearer(e.issueToken(t, true))

	parse := func(raw string) map[string]any {
		t.Helper()
		var value map[string]any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatal("parse layout", err)
		}
		return value
	}
	want := parse(layout)
	original, versions, _ := resumeState(t, e)
	read := func(headers map[string]string) map[string]any {
		t.Helper()
		r := e.request(t, "GET", path, nil, headers)
		if r.Code != 200 || strings.Contains(r.Body.String(), "Private summary") || strings.Contains(r.Body.String(), "Original bullets") {
			t.Fatal("sent layout preview", r.Code, r.Body)
		}
		return decodeBody[map[string]any](t, r)
	}
	post := func(key string, body any, code int, replay bool) {
		t.Helper()
		if !validIdempotencyKey(key) {
			t.Fatal("invalid fixture key", key)
		}
		writer["Idempotency-Key"] = key
		r := e.request(t, "POST", path, body, writer)
		if r.Code != code || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("%s: %d %s want %d replay=%t", key, r.Code, r.Body, code, replay)
		}
	}
	checkState := func(label string) {
		t.Helper()
		var frozen, sections []byte
		var unchanged bool
		err := db.DB.QueryRow(`SELECT frozen,sections,"sentAt" IS NOT NULL AND status='SCREENING' AND "archivedAt" IS NULL AND "awaitingReview"=false AND "showPhoto" IS NULL AND "followThemeLayout" IS NULL FROM "Application" WHERE id='app-sent'`).Scan(&frozen, &sections, &unchanged)
		if err != nil || !unchanged {
			t.Fatal(label, "delivery state", err)
		}
		var gotFrozen, wantFrozen, gotLayout map[string]any
		if json.Unmarshal(frozen, &gotFrozen) != nil || json.Unmarshal([]byte(sentFixture), &wantFrozen) != nil || !reflect.DeepEqual(gotFrozen, wantFrozen) {
			t.Fatal(label, "changed frozen settings", gotFrozen)
		}
		if json.Unmarshal(sections, &gotLayout) != nil || !reflect.DeepEqual(gotLayout, want) {
			t.Fatal(label, "changed layout", gotLayout)
		}
	}
	rowKeys := func(data map[string]any) []string {
		t.Helper()
		rows, ok := data["rows"].([]any)
		if !ok {
			t.Fatal("missing rows", data)
		}
		keys := make([]string, len(rows))
		for i, raw := range rows {
			row, ok := raw.(map[string]any)
			if !ok {
				t.Fatal("invalid row", raw)
			}
			keys[i], _ = row["key"].(string)
		}
		return keys
	}
	apply := func(key string, body map[string]any) {
		t.Helper()
		post(key, body, 204, false)
		checkState(key)
		rev := read(writer)["revision"]
		post(key, body, 204, true)
		if got := read(writer)["revision"]; got != rev {
			t.Fatal(key, "replay changed revision")
		}
		checkState(key + "-replay")
	}

	before := read(reader)
	if before["applicationId"] != "app-sent" || before["profileId"] != "profile-1" || before["followsBase"] != false ||
		before["addresses"] != false || before["entrySkills"] != true || before["split"] != false {
		t.Fatal(before)
	}
	if keys := rowKeys(before); !reflect.DeepEqual(keys, []string{"summary", "experience"}) {
		t.Fatal("initial rows", keys)
	}
	rows := before["rows"].([]any)
	summary, experience := rows[0].(map[string]any), rows[1].(map[string]any)
	if summary["title"] != "Saved" || summary["hidden"] != false || summary["sidebar"] != false || summary["name"] == "" ||
		experience["title"] != "" || experience["hidden"] != false || experience["sidebar"] != false || experience["name"] == "" {
		t.Fatal("initial row fields", rows)
	}
	rev := before["revision"].(string)
	if rev == "" {
		t.Fatal("missing revision")
	}

	reader["Idempotency-Key"] = "sent-sections-readonly"
	if r := e.request(t, "POST", path, map[string]any{"revision": rev, "confirm": true, "action": "HIDE", "section": "experience"}, reader); r.Code != 403 {
		t.Fatal("read only", r.Code, r.Body)
	}
	checkState("readonly")
	if got := read(writer)["revision"]; got != rev {
		t.Fatal("readonly changed revision")
	}

	for _, raw := range []any{nil, `null`, `{}`, `{"order":42}`} {
		if raw == nil {
			db.Exec(`UPDATE "Application" SET sections=NULL WHERE id='app-sent'`)
		} else {
			db.Exec(`UPDATE "Application" SET sections=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, raw)
		}
		if r := e.request(t, "GET", path, nil, writer); r.Code != 409 {
			t.Fatal("missing or invalid layout GET", raw, r.Code, r.Body)
		}
		post("sent-sections-invalid-layout", map[string]any{"revision": rev, "confirm": true, "action": "HIDE", "section": "experience"}, 409, false)
	}
	db.Exec(`UPDATE "Application" SET sections=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, layout)
	if got := read(writer)["revision"]; got != rev {
		t.Fatal("restored layout revision", got)
	}
	checkState("restore-layout")

	db.Exec(`UPDATE "Application" SET frozen=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, strings.Replace(sentFixture, `"LETTER"`, `"A4"`, 1))
	if got := read(writer)["revision"]; got == rev {
		t.Fatal("frozen settings not in revision")
	}
	post("sent-sections-frozen-stale", map[string]any{"revision": rev, "confirm": true, "action": "HIDE", "section": "experience"}, 409, false)
	db.Exec(`UPDATE "Application" SET frozen=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, sentFixture)
	checkState("restore-frozen")
	db.Exec(`UPDATE "Application" SET sections=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, strings.Replace(layout, `"future":{"keep":true}`, `"future":{"keep":false}`, 1))
	if got := read(writer)["revision"]; got == rev {
		t.Fatal("hidden layout fields not in revision")
	}
	post("sent-sections-layout-stale", map[string]any{"revision": rev, "confirm": true, "action": "HIDE", "section": "experience"}, 409, false)
	db.Exec(`UPDATE "Application" SET sections=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, layout)
	if got := read(writer)["revision"]; got != rev {
		t.Fatal("restored preview changed", got)
	}

	validBody := map[string]any{"revision": rev, "confirm": true, "action": "ADDRESS"}
	for _, body := range []map[string]any{
		{"revision": rev, "action": "HIDE", "section": "experience"},
		{"revision": rev, "confirm": false, "action": "HIDE", "section": "experience"},
		{"revision": rev, "confirm": "true", "action": "HIDE", "section": "experience"},
		{"revision": rev, "confirm": true, "action": "FOLLOW"},
		{"revision": rev, "confirm": true, "action": "RENAME", "section": "summary"},
		{"revision": rev, "confirm": true, "action": "HIDE"},
		{"revision": rev, "confirm": true, "action": "TITLE", "section": "summary", "title": nil},
		{"revision": rev, "confirm": true, "action": "TITLE", "section": "summary", "title": 7},
		{"revision": rev, "confirm": true, "action": "ADDRESS", "section": "summary"},
		{"revision": rev, "confirm": true, "action": "ADDRESS", "title": "Unexpected"},
	} {
		post("sent-sections-validation", body, 400, false)
	}
	post("sent-sections-validation", map[string]any{"revision": "", "confirm": true, "action": "ADDRESS"}, 400, false)
	writer["Idempotency-Key"] = "short-layout-15"
	if validIdempotencyKey(writer["Idempotency-Key"]) {
		t.Fatal("short fixture key unexpectedly valid")
	}
	if r := e.request(t, "POST", path, validBody, writer); r.Code != 400 {
		t.Fatal("short idempotency key", r.Code, r.Body)
	}
	delete(writer, "Idempotency-Key")
	if r := e.request(t, "POST", path, validBody, writer); r.Code != 400 {
		t.Fatal("missing idempotency key", r.Code, r.Body)
	}
	checkState("invalid")
	if got := read(writer)["revision"]; got != rev {
		t.Fatal("invalid edits changed revision", got)
	}

	titleBody := map[string]any{"revision": rev, "confirm": true, "action": "TITLE", "section": "summary", "title": "Selected work"}
	db.SeedJob(storetest.JobFixture{ID: "sent-layout-writer", ApplicationID: "app-sent", Key: "sent-layout-writer", Type: "refine", Input: `{}`})
	post("sent-sections-writer-gate", titleBody, 409, false)
	checkState("writer-gate")
	db.Exec(`DELETE FROM "Job" WHERE id='sent-layout-writer'`)
	want["titles"] = map[string]any{"summary": "Selected work"}
	post("sent-sections-title", titleBody, 204, false)
	checkState("title")
	afterTitle := read(writer)
	post("sent-sections-title", titleBody, 204, true)
	if got := read(writer)["revision"]; got != afterTitle["revision"] {
		t.Fatal("title replay changed revision")
	}
	if rows := read(writer)["rows"].([]any); rows[0].(map[string]any)["title"] != "Selected work" {
		t.Fatal("title not projected", rows)
	}
	post("sent-sections-title", map[string]any{"revision": rev, "confirm": true, "action": "TITLE", "section": "summary", "title": "Other"}, 409, false)
	post("sent-sections-stale-preview", titleBody, 409, false)
	checkState("title-mismatch")

	orderBody := func(revision any, action string) map[string]any {
		return map[string]any{"revision": revision, "confirm": true, "action": action, "section": "summary"}
	}
	rev = read(writer)["revision"].(string)
	post("sent-sections-order-edge", orderBody(rev, "UP"), 400, false)
	want["order"] = []any{"experience", "summary", "volunteering", "projects", "education", "certifications", "publications", "references", "skills", "languages"}
	apply("sent-sections-order", orderBody(rev, "DOWN"))
	if keys := rowKeys(read(writer)); !reflect.DeepEqual(keys, []string{"experience", "summary"}) {
		t.Fatal("reordered rows", keys)
	}
	post("sent-sections-order-stale", orderBody(rev, "DOWN"), 409, false)
	checkState("order-stale")

	rev = read(writer)["revision"].(string)
	want["off"] = []any{"languages", "experience"}
	apply("sent-sections-hide", map[string]any{"revision": rev, "confirm": true, "action": "HIDE", "section": "experience"})
	rows = read(writer)["rows"].([]any)
	if rows[0].(map[string]any)["hidden"] != true || rows[1].(map[string]any)["hidden"] != false {
		t.Fatal("hidden state", rows)
	}
	post("sent-sections-hidden-move", map[string]any{"revision": read(writer)["revision"], "confirm": true, "action": "DOWN", "section": "experience"}, 400, false)
	rev = read(writer)["revision"].(string)
	want["off"] = []any{"languages"}
	apply("sent-sections-show", map[string]any{"revision": rev, "confirm": true, "action": "SHOW", "section": "experience"})
	rows = read(writer)["rows"].([]any)
	if rows[0].(map[string]any)["hidden"] != false {
		t.Fatal("shown state", rows)
	}

	want["links"] = "ADDRESS"
	apply("sent-sections-address", map[string]any{"revision": read(writer)["revision"], "confirm": true, "action": "ADDRESS"})
	if read(writer)["addresses"] != true {
		t.Fatal("ADDRESS not projected")
	}
	delete(want, "links")
	apply("sent-sections-label", map[string]any{"revision": read(writer)["revision"], "confirm": true, "action": "LABEL"})
	if read(writer)["addresses"] != false {
		t.Fatal("LABEL not projected")
	}

	want["entrySkills"] = false
	apply("sent-sections-hide-skills", map[string]any{"revision": read(writer)["revision"], "confirm": true, "action": "HIDE_SKILLS"})
	if read(writer)["entrySkills"] != false {
		t.Fatal("HIDE_SKILLS not projected")
	}
	want["entrySkills"] = true
	apply("sent-sections-show-skills", map[string]any{"revision": read(writer)["revision"], "confirm": true, "action": "SHOW_SKILLS"})
	if read(writer)["entrySkills"] != true {
		t.Fatal("SHOW_SKILLS not projected")
	}

	final := read(writer)
	finalRev := final["revision"].(string)
	gateBody := map[string]any{"revision": finalRev, "confirm": true, "action": "ADDRESS"}
	writer["Idempotency-Key"] = "sent-sections-wrong-scope"
	for _, target := range []string{
		"/api/mobile/v1/applications/app-sent/sent-sections?profileId=profile-2",
		"/api/mobile/v1/applications/app-other/sent-sections?profileId=profile-2",
		"/api/mobile/v1/applications/app-other/sent-sections?profileId=profile-1",
	} {
		if r := e.request(t, "GET", target, nil, writer); r.Code != 404 {
			t.Fatal("scope GET", target, r.Code, r.Body)
		}
		if r := e.request(t, "POST", target, gateBody, writer); r.Code != 404 {
			t.Fatal("scope POST", target, r.Code, r.Body)
		}
	}
	db.Exec(`UPDATE "Application" SET "sentAt"=NULL WHERE id='app-sent'`)
	if r := e.request(t, "GET", path, nil, writer); r.Code != 404 {
		t.Fatal("unsent GET", r.Code, r.Body)
	}
	post("sent-sections-unsent", gateBody, 404, false)
	db.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-sent'`, decisionStamp)
	db.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-sent'`)
	if r := e.request(t, "GET", path, nil, writer); r.Code != 404 {
		t.Fatal("review GET", r.Code, r.Body)
	}
	post("sent-sections-review", gateBody, 404, false)
	db.Exec(`UPDATE "Application" SET "awaitingReview"=false WHERE id='app-sent'`)
	db.Exec(`UPDATE "Application" SET "archivedAt"=? WHERE id='app-sent'`, decisionStamp)
	if r := e.request(t, "GET", path, nil, writer); r.Code != 404 {
		t.Fatal("archived GET", r.Code, r.Body)
	}
	post("sent-sections-archived", gateBody, 404, false)
	db.Exec(`UPDATE "Application" SET "archivedAt"=NULL WHERE id='app-sent'`)
	checkState("gates")

	final = read(reader)
	current, history, _ := resumeState(t, e)
	if !reflect.DeepEqual(current, original) || !reflect.DeepEqual(history, versions) {
		t.Fatal("layout change modified document content or version history")
	}
	want["order"] = parse(layout)["order"]
	apply("sent-sections-up", orderBody(final["revision"], "UP"))
	want["order"] = []any{"experience", "summary", "volunteering", "projects", "education", "certifications", "publications", "references", "skills", "languages"}
	apply("sent-sections-down", orderBody(read(writer)["revision"], "DOWN"))
	final = read(reader)
	if final["applicationId"] != "app-sent" || final["entrySkills"] != true || final["addresses"] != false {
		t.Fatal("final layout", final)
	}
	rows = final["rows"].([]any)
	if rows[0].(map[string]any)["key"] != "experience" || rows[1].(map[string]any)["title"] != "Selected work" {
		t.Fatal("final rows", rows)
	}
}
