//go:build integration

package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestSentSkills(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	c := &e.server.config
	const path = "/api/mobile/v1/applications/app-sent/sent-entry-skills?profileId=profile-1"
	for _, flags := range [][3]bool{
		{false, false, false},
		{true, false, true},
		{true, true, false},
		{false, true, true},
	} {
		c.GoDocumentWrites, c.SentCopyEdits, c.SentEntrySkills = flags[0], flags[1], flags[2]
		for _, method := range []string{"GET", "POST"} {
			if r := e.request(t, method, path, nil, nil); r.Code != 404 {
				t.Fatal("disabled", flags, method, r.Code)
			}
		}
		if e.server.capabilities(domain.Identity{})["documents.sentCopy.entrySkills"] {
			t.Fatal("disabled capability", flags)
		}
	}
	c.GoDocumentWrites, c.SentCopyEdits, c.SentEntrySkills = true, true, true
	if !e.server.capabilities(domain.Identity{})["documents.sentCopy.entrySkills"] ||
		e.server.capabilities(domain.Identity{ReadOnly: true})["documents.sentCopy.entrySkills"] {
		t.Fatal("sent entry skills capability")
	}

	token := e.issueToken(t, false)
	writer, reader := bearer(token), bearer(e.issueToken(t, true))
	copy := strings.Replace(sentFixture, `"experience":`, `"skills":[{"id":"go","name":"Go","group":""},{"id":"rust","name":"Rust","group":""}],"experience":`, 1)
	copy = strings.Replace(copy, `"skillIds":[]`, `"skillIds":["go","rust"]`, 1)
	const layout = `{"order":[],"off":["summary"],"skillsOf":{"project:other":["go"]},"future":42}`
	setSections := func(raw any) {
		if raw == nil {
			db.Exec(`UPDATE "Application" SET sections=NULL WHERE id='app-sent'`)
			return
		}
		db.Exec(`UPDATE "Application" SET sections=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, raw)
	}
	db.Exec(`UPDATE "Application" SET frozen=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, copy)

	post := func(target, key string, body map[string]any, code int, replay bool) {
		t.Helper()
		writer["Idempotency-Key"] = "sent-entry-skills-" + key
		if !validIdempotencyKey(writer["Idempotency-Key"]) {
			t.Fatal("invalid fixture key", key)
		}
		r := e.request(t, "POST", target, body, writer)
		if r.Code != code || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatal(key, r.Code, r.Body)
		}
	}
	preview := func() domain.DraftSectionChoices {
		t.Helper()
		r := e.request(t, "GET", path, nil, writer)
		if r.Code != 200 {
			t.Fatal("preview", r.Code, r.Body)
		}
		p := decodeBody[domain.DraftSectionChoices](t, r)
		if p.ProfileID != "profile-1" || p.ApplicationID != "app-sent" {
			t.Fatal("preview scope", p)
		}
		return p
	}
	choice := func(p domain.DraftSectionChoices) domain.DraftSectionChoice {
		t.Helper()
		if len(p.Choices) != 1 || p.Choices[0].Key != "experience:1" || p.Choices[0].Format != "SKILLS" {
			t.Fatal("skills choices", p.Choices)
		}
		return p.Choices[0]
	}
	decode := func(raw json.RawMessage, out any) {
		t.Helper()
		if json.Unmarshal(raw, out) != nil {
			t.Fatal("choice fields", string(raw))
		}
	}
	options := func(p domain.DraftSectionChoices) []domain.DraftSectionChoice {
		t.Helper()
		var out []domain.DraftSectionChoice
		decode(choice(p).Fields["options"], &out)
		return out
	}
	selected := func(p domain.DraftSectionChoices) []string {
		t.Helper()
		var out []string
		decode(choice(p).Fields["selected"], &out)
		return out
	}
	bodyWith := func(revision string, skills any) map[string]any {
		return map[string]any{"revision": revision, "confirm": true, "unitId": "experience:1", "skills": skills}
	}

	setSections(layout)
	p := preview()
	if got, want := options(p), []domain.DraftSectionChoice{{Key: "go", Name: "Go"}, {Key: "rust", Name: "Rust"}}; !reflect.DeepEqual(got, want) {
		t.Fatal("frozen linked options", got)
	}
	if got := selected(p); !reflect.DeepEqual(got, []string{"go", "rust"}) {
		t.Fatal("initial selection", got)
	}
	for i, raw := range []any{nil, `null`, `{"order":[],"skillsOf":null}`} {
		setSections(raw)
		if r := e.request(t, "GET", path, nil, writer); r.Code != 409 {
			t.Fatal("invalid sections GET", raw, r.Code, r.Body)
		}
		post(path, []string{"missing-layout", "invalid-json-null", "invalid-layout"}[i], bodyWith(p.Revision, []string{"rust", "go"}), 409, false)
	}
	setSections(layout)
	p = preview()
	// Exercise draft ownership independently from route gating.
	c.DraftSections, c.DraftEntrySkills = true, true
	for _, target := range []string{
		"/api/mobile/v1/applications/app-sent/draft-entry-skills?profileId=profile-1",
		"/api/mobile/v1/applications/app-sent/sent-entry-skills?profileId=profile-2",
		"/api/mobile/v1/applications/app-other/sent-entry-skills?profileId=profile-1",
		"/api/mobile/v1/applications/app-other/sent-entry-skills?profileId=profile-2",
	} {
		if r := e.request(t, "GET", target, nil, writer); r.Code != 404 {
			t.Fatal("scope", target, r.Code)
		}
		post(target, "wrong-scope", bodyWith(p.Revision, []string{"rust", "go"}), 404, false)
	}
	c.DraftSections, c.DraftEntrySkills = false, false
	// Keep the résumé, frozen data and matching profile so only sentAt changes.
	db.Exec(`UPDATE "Application" SET "sentAt"=NULL WHERE id='app-sent'`)
	if r := e.request(t, "GET", path, nil, writer); r.Code != 404 {
		t.Fatal("missing send time", r.Code)
	}
	post(path, "missing-send-time", bodyWith(p.Revision, []string{}), 404, false)
	db.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-sent'`, decisionStamp)
	p = preview()
	if r := e.request(t, "GET", path, nil, reader); r.Code != 200 {
		t.Fatal("reader preview", r.Code, r.Body)
	}
	reader["Idempotency-Key"] = "read-only-sent-skills"
	if r := e.request(t, "POST", path, bodyWith(p.Revision, []string{"rust", "go"}), reader); r.Code != 403 {
		t.Fatal("reader", r.Code, r.Body)
	}

	before, versions, _ := resumeState(t, e)
	checkState := func(key string, want []string, present bool) {
		t.Helper()
		var frozen, rawSections []byte
		if err := db.DB.QueryRow(`SELECT frozen,sections FROM "Application" WHERE id='app-sent' AND "sentAt" IS NOT NULL AND status='SCREENING'`).Scan(&frozen, &rawSections); err != nil {
			t.Fatal(key, err)
		}
		var gotFrozen, wantFrozen map[string]any
		if json.Unmarshal(frozen, &gotFrozen) != nil || json.Unmarshal([]byte(copy), &wantFrozen) != nil || !reflect.DeepEqual(gotFrozen, wantFrozen) {
			t.Fatal(key, "changed frozen settings or wording")
		}
		var gotLayout, wantLayout map[string]any
		if json.Unmarshal(rawSections, &gotLayout) != nil || json.Unmarshal([]byte(layout), &wantLayout) != nil {
			t.Fatal(key, "invalid layout")
		}
		wantSkills := wantLayout["skillsOf"].(map[string]any)
		if present {
			values := make([]any, len(want))
			for i, value := range want {
				values[i] = value
			}
			wantSkills["experience:1"] = values
		} else {
			delete(wantSkills, "experience:1")
		}
		if !reflect.DeepEqual(gotLayout, wantLayout) {
			t.Fatal(key, "changed layout", gotLayout)
		}
		doc, _, _ := resumeState(t, e)
		if !reflect.DeepEqual(doc.Units, before.Units) || !reflect.DeepEqual(doc.Trimmed, before.Trimmed) {
			t.Fatal(key, "changed wording or omissions")
		}
	}

	body := bodyWith(p.Revision, []string{"rust", "go"})
	for i, skills := range []any{[]string{"foreign"}, []string{"go", "go"}, nil} {
		post(path, []string{"invalid-foreign", "invalid-duplicate", "invalid-null"}[i], bodyWith(p.Revision, skills), 400, false)
	}
	combined := bodyWith(p.Revision, []string{"rust", "go"})
	combined["skillsRevision"] = p.Revision
	post(path, "combined-skills-revision", combined, 400, false)
	combined = bodyWith(p.Revision, []string{"rust", "go"})
	combined["entry"] = map[string]any{"role": "Lead"}
	post(path, "combined-entry", combined, 400, false)
	unconfirmed := bodyWith(p.Revision, []string{"rust", "go"})
	unconfirmed["confirm"] = false
	post(path, "unconfirmed", unconfirmed, 400, false)
	checkState("invalid", []string{"go", "rust"}, false)

	setSections(strings.Replace(layout, `"project:other":["go"]`, `"project:other":["rust"]`, 1))
	post(path, "stale-layout", body, 409, false)
	setSections(layout)
	checkState("stale", []string{"go", "rust"}, false)

	mutate := func(key string, selection []string) {
		t.Helper()
		p := preview()
		body := bodyWith(p.Revision, selection)
		_, historyBefore, _ := resumeState(t, e)
		post(path, key, body, 204, false)
		_, historyAfter, _ := resumeState(t, e)
		if len(historyAfter) <= len(historyBefore) {
			t.Fatal(key, "missing history")
		}
		post(path, key, body, 204, true)
		_, historyReplay, _ := resumeState(t, e)
		if len(historyReplay) != len(historyAfter) {
			t.Fatal(key, "replay changed history")
		}
		present := !reflect.DeepEqual(selection, []string{"go", "rust"})
		checkState(key, selection, present)
		if got := selected(preview()); !reflect.DeepEqual(got, selection) {
			t.Fatal(key, "selected", got)
		}
	}
	mutate("reorder", []string{"rust", "go"})
	post(path, "reorder", bodyWith(preview().Revision, []string{}), 409, false)
	post(path, "old-preview", bodyWith(p.Revision, []string{}), 409, false)
	_, afterFirst, _ := resumeState(t, e)
	added := len(afterFirst) - len(versions)
	if added != 2 {
		t.Fatal("reorder did not preserve initial history", added)
	}
	baseline := afterFirst[added-1].ID
	mutate("reset", []string{"go", "rust"})
	mutate("hide", []string{})

	_, _, restore := resumeState(t, e)
	restore["change"] = map[string]string{"operation": "restore", "versionId": baseline}
	if r := postResume(t, e, token, "restore-sent-skills", restore); r.Code != 200 {
		t.Fatal("restore", r.Code, r.Body)
	}
	checkState("restore", []string{"go", "rust"}, false)
	if got := selected(preview()); !reflect.DeepEqual(got, []string{"go", "rust"}) {
		t.Fatal("restored selection", got)
	}

	details := strings.Replace(path, "sent-entry-skills", "sent-entry-details", 1)
	r := e.request(t, "GET", details, nil, writer)
	if r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	title := decodeBody[domain.DraftSectionChoices](t, r)
	fields := title.Choices[0].Fields
	fields["role"] = json.RawMessage(`"Lead"`)
	both := bodyWith(title.Revision, []string{})
	both["entry"], both["skillsRevision"] = fields, title.Revision
	post(details, "wrong-preview", both, 409, false)
	both["skillsRevision"] = preview().Revision
	c.SentEntrySkills = false
	c.DraftEntrySkills, c.DraftSections = true, true
	post(details, "disabled-combined", both, 400, false)
	c.SentEntrySkills = true
	c.DraftEntrySkills, c.DraftSections = false, false
	_, previous, _ := resumeState(t, e)
	post(details, "combined", both, 204, false)
	post(details, "combined", both, 204, true)
	updated, history, undo := resumeState(t, e)
	role := func() string {
		t.Helper()
		r := e.request(t, "GET", details, nil, writer)
		if r.Code != 200 {
			t.Fatal(r.Code, r.Body)
		}
		return string(decodeBody[domain.DraftSectionChoices](t, r).Choices[0].Fields["role"])
	}
	if len(history) != len(previous)+1 || role() != `"Lead"` ||
		updated.Units[1].Text != before.Units[1].Text || !reflect.DeepEqual(selected(preview()), []string{}) {
		t.Fatal("combined edit did not save both in one version", updated.Units)
	}
	undo["change"] = map[string]string{"operation": "restore", "versionId": previous[0].ID}
	if r := postResume(t, e, token, "restore-sent-combined", undo); r.Code != 200 {
		t.Fatal(r.Code, r.Body)
	}
	restored, _, _ := resumeState(t, e)
	if role() != `"Designer"` || !reflect.DeepEqual(restored.Units, before.Units) || !reflect.DeepEqual(selected(preview()), []string{"go", "rust"}) {
		t.Fatal("combined restore")
	}
}
