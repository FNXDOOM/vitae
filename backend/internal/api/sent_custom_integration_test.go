//go:build integration

package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestSentCustom(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	seedCustomSections(t, e)
	c := &e.server.config
	const base = "/api/mobile/v1/applications/app-sent/"
	const query = "?profileId=profile-1"
	const sections = base + "sent-custom-sections" + query
	const items = base + "sent-custom-items" + query
	for _, flags := range [][4]bool{
		{false, false, false, false},
		{false, true, true, true},
		{true, false, true, true},
		{true, true, false, false},
	} {
		c.GoDocumentWrites, c.SentCopyEdits, c.SentCustomSections, c.SentCustomItems = flags[0], flags[1], flags[2], flags[3]
		for _, path := range []string{sections, items} {
			for _, method := range []string{"GET", "POST"} {
				if r := e.request(t, method, path, nil, nil); r.Code != 404 {
					t.Fatal("disabled", flags, method, path, r.Code)
				}
			}
		}
	}
	c.GoDocumentWrites, c.SentCopyEdits, c.SentCustomSections, c.SentCustomItems = true, true, true, true
	layout := `{"order":[],"off":["summary"],"extension":42}`
	db.Exec(`UPDATE "Application" SET frozen=`+db.JSONPlaceholder()+`,sections=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, sentFixture, layout)
	token := e.issueToken(t, false)
	writer, reader := bearer(token), bearer(e.issueToken(t, true))
	original, _, _ := resumeState(t, e)
	for _, create := range []bool{false, true} {
		c.SentCustomSections, c.SentCustomItems = create, !create
		for path, enabled := range map[string]bool{sections: create, items: !create} {
			want := 404
			if enabled {
				want = 200
			}
			if r := e.request(t, "GET", path, nil, writer); r.Code != want {
				t.Fatal("independent switch", path, r.Code)
			}
		}
	}
	c.SentCustomSections, c.SentCustomItems = true, true
	if !e.server.capabilities(domain.Identity{})["documents.sentCopy.createSection"] || e.server.capabilities(domain.Identity{ReadOnly: true})["documents.sentCopy.createSection"] ||
		!e.server.capabilities(domain.Identity{})["documents.sentCopy.addItem"] || e.server.capabilities(domain.Identity{ReadOnly: true})["documents.sentCopy.addItem"] {
		t.Fatal("sent custom capabilities")
	}
	for _, path := range []string{
		"/api/mobile/v1/applications/app-sent/sent-custom-sections?profileId=profile-2",
		"/api/mobile/v1/applications/app-sent/sent-custom-items?profileId=profile-2",
		"/api/mobile/v1/applications/app-other/sent-custom-sections?profileId=profile-2",
		"/api/mobile/v1/applications/app-other/sent-custom-items?profileId=profile-2",
	} {
		if r := e.request(t, "GET", path, nil, writer); r.Code != 404 {
			t.Fatal("scope", path, r.Code)
		}
	}
	get := func(path string, hidden ...string) domain.DraftSectionChoices {
		t.Helper()
		r := e.request(t, "GET", path, nil, writer)
		if r.Code != 200 {
			t.Fatal("preview", path, r.Code, r.Body)
		}
		for _, text := range append([]string{"Private summary", "Original bullets", "Original custom section", "Original custom item", "Foreign custom section", "Foreign item"}, hidden...) {
			if strings.Contains(r.Body.String(), text) {
				t.Fatal("preview leaked", path, text, r.Body)
			}
		}
		choices := decodeBody[domain.DraftSectionChoices](t, r)
		if choices.ProfileID != "profile-1" || choices.ApplicationID != "app-sent" {
			t.Fatal("preview scope", path, choices)
		}
		if path == sections && (choices.Choices == nil || len(choices.Choices) != 0) {
			t.Fatal("creation preview must contain an empty choices array")
		}
		return choices
	}
	checkState := func(key string) {
		t.Helper()
		var frozen, savedLayout []byte
		var unchanged bool
		err := db.DB.QueryRow(`SELECT a.frozen,a.sections,a."sentAt" IS NOT NULL AND a.status='SCREENING'
			AND (SELECT COUNT(*) FROM "CustomSection" WHERE "profileId"='profile-1')=1
			AND (SELECT COUNT(*) FROM "CustomItem" i JOIN "CustomSection" s ON s.id=i."sectionId" WHERE s."profileId"='profile-1')=1
			AND EXISTS(SELECT 1 FROM "CustomSection" WHERE id='custom-section-original' AND "profileId"='profile-1' AND title='Original custom section' AND format='ENTRIES')
			AND EXISTS(SELECT 1 FROM "CustomItem" WHERE id='custom-item-original' AND "sectionId"='custom-section-original' AND title='Original custom item' AND details='Original item details')
			AND EXISTS(SELECT 1 FROM "Profile" WHERE id='profile-1' AND name='Backend' AND headline='Product designer' AND summary='')
			FROM "Application" a WHERE a.id='app-sent'`).Scan(&frozen, &savedLayout, &unchanged)
		if err != nil || !unchanged {
			t.Fatal(key, "delivery or shared profile state", err)
		}
		var got, want, actualLayout, expectedLayout map[string]any
		if json.Unmarshal(frozen, &got) != nil || json.Unmarshal([]byte(sentFixture), &want) != nil ||
			json.Unmarshal(savedLayout, &actualLayout) != nil || json.Unmarshal([]byte(layout), &expectedLayout) != nil {
			t.Fatal(key, "invalid saved copy")
		}
		checkDeliverySettings(t, got, want)
		if !reflect.DeepEqual(actualLayout, expectedLayout) {
			t.Fatal(key, "changed layout", actualLayout)
		}
	}
	post := func(path, key string, body map[string]any, code int, replay bool) {
		t.Helper()
		writer["Idempotency-Key"] = key
		r := e.request(t, "POST", path, body, writer)
		if r.Code != code || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatal(key, r.Code, r.Body)
		}
		checkState(key)
	}

	body := map[string]any{"revision": get(sections).Revision, "confirm": true, "title": "Interests", "format": "INLINE", "item": map[string]any{"title": "Climbing"}}
	if r := e.request(t, "GET", sections, nil, reader); r.Code != 200 {
		t.Fatal("reader sections preview", r.Code)
	}
	if r := e.request(t, "POST", sections, body, reader); r.Code != 403 {
		t.Fatal("reader section", r.Code)
	}
	item := body["item"].(map[string]any)
	body["confirm"] = false
	post(sections, "sent-section-inline", body, 400, false)
	body["confirm"] = true
	item["link"] = "unexpected"
	post(sections, "sent-section-inline", body, 400, false)
	delete(item, "link")
	item["title"] = " "
	post(sections, "sent-section-inline", body, 400, false)
	item["title"] = "Climbing"
	post(sections, "sent-section-inline", body, 204, false)
	post(sections, "sent-section-inline", body, 204, true)
	body["title"] = "Renamed"
	post(sections, "sent-section-inline", body, 409, false)
	body["title"] = "Interests"
	post(sections, "sent-section-stale", body, 409, false)

	body = map[string]any{"revision": get(sections, "Climbing").Revision, "confirm": true, "title": "Awards", "format": "LINES", "item": map[string]any{"title": "Grant", "link": "example.org"}}
	post(sections, "sent-section-lines", body, 204, false)
	post(sections, "sent-section-lines", body, 204, true)
	body = map[string]any{"revision": get(sections, "Grant").Revision, "confirm": true, "title": "Talks", "format": "ENTRIES", "item": map[string]any{"title": "Design", "subtitle": "Conference", "details": "- Presented", "link": "", "startYear": 2025, "startMonth": 3, "endYear": nil, "endMonth": nil, "current": true}}
	post(sections, "sent-section-entries", body, 204, false)
	post(sections, "sent-section-entries", body, 204, true)

	p := get(items, "Climbing", "Grant", "Presented", "Design")
	if r := e.request(t, "GET", items, nil, reader); r.Code != 200 {
		t.Fatal("reader items preview", r.Code)
	}
	keys := map[string]string{}
	formats := map[string]string{}
	for _, choice := range p.Choices {
		keys[choice.Name], formats[choice.Name] = choice.Key, choice.Format
		if choice.Detail != "" || choice.Fields != nil || !strings.HasPrefix(choice.Key, "custom:") {
			t.Fatal("item choice", choice)
		}
	}
	if len(p.Choices) != 3 || keys["Interests"] == "" || keys["Awards"] == "" || keys["Talks"] == "" ||
		formats["Interests"] != "INLINE" || formats["Awards"] != "LINES" || formats["Talks"] != "ENTRIES" {
		t.Fatal("item choices", p.Choices)
	}
	// Hide a created section; appending an item must preserve visibility.
	layout = `{"order":[],"off":["` + keys["Interests"] + `","summary"],"extension":42}`
	db.Exec(`UPDATE "Application" SET sections=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, layout)
	item = map[string]any{"title": "Swimming"}
	body = map[string]any{"revision": p.Revision, "confirm": true, "section": keys["Interests"], "format": "INLINE", "item": item}
	post(items, "sent-stale-layout", body, 409, false)
	body["revision"] = get(items, "Climbing", "Grant", "Presented", "Design").Revision
	if r := e.request(t, "POST", items, body, reader); r.Code != 403 {
		t.Fatal("reader item", r.Code)
	}
	body["confirm"] = false
	post(items, "sent-item-inline", body, 400, false)
	body["confirm"] = true
	item["id"] = "client-generated"
	post(items, "sent-item-inline", body, 400, false)
	delete(item, "id")
	post(items, "sent-item-inline", body, 204, false)
	post(items, "sent-item-inline", body, 204, true)
	item["title"] = "Running"
	post(items, "sent-item-inline", body, 409, false)
	post(items, "sent-item-inline-again", body, 409, false)
	p = get(items, "Climbing", "Swimming", "Running")
	body["revision"] = p.Revision
	post(items, "sent-item-inline-again", body, 204, false)

	p = get(items, "Swimming", "Running")
	body = map[string]any{"revision": p.Revision, "confirm": true, "section": keys["Awards"], "format": "INLINE", "item": map[string]any{"title": "Mismatch"}}
	post(items, "sent-item-mismatch", body, 409, false)
	body = map[string]any{"revision": p.Revision, "confirm": true, "section": keys["Awards"], "format": "LINES", "item": map[string]any{"title": "Medal", "link": ""}}
	post(items, "sent-item-lines-add", body, 204, false)
	post(items, "sent-item-lines-add", body, 204, true)
	p = get(items, "Medal", "Grant")
	body = map[string]any{"revision": p.Revision, "confirm": true, "section": keys["Talks"], "format": "ENTRIES", "item": map[string]any{"title": "Workshop", "subtitle": "Meetup", "details": "- Hosted", "link": "", "startYear": nil, "startMonth": nil, "endYear": nil, "endMonth": nil, "current": false}}
	for _, id := range []string{"original", "foreign"} {
		body["section"] = "custom:custom-section-" + id
		post(items, "sent-item-"+id, body, 409, false)
	}
	body["section"] = keys["Talks"]
	before, versions, _ := resumeState(t, e)
	readCopy := func() map[string]any {
		t.Helper()
		var raw []byte
		var snapshot map[string]any
		if err := db.DB.QueryRow(`SELECT frozen FROM "Application" WHERE id='app-sent'`).Scan(&raw); err != nil || json.Unmarshal(raw, &snapshot) != nil {
			t.Fatal("read private copy", err)
		}
		return snapshot
	}
	beforeCopy := readCopy()
	post(items, "sent-item-entries", body, 204, false)
	post(items, "sent-item-entries", body, 204, true)

	var raw []byte
	if err := db.DB.QueryRow(`SELECT frozen FROM "Application" WHERE id='app-sent'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Profile struct{ CustomSections []domain.CustomSection }
	}
	if json.Unmarshal(raw, &saved) != nil || len(saved.Profile.CustomSections) != 3 {
		t.Fatal("saved custom sections", saved)
	}
	titles := map[string][]string{}
	for _, section := range saved.Profile.CustomSections {
		if section.ID == "" || section.CountsAs != "EXTRA_ACTIVITIES" || keys[section.Title] != "custom:"+section.ID {
			t.Fatal("saved section", section)
		}
		for _, savedItem := range section.Items {
			if savedItem.ID == "" || !savedItem.OnResumes {
				t.Fatal("saved item", savedItem)
			}
			titles[section.Title] = append(titles[section.Title], savedItem.Title)
		}
	}
	if !reflect.DeepEqual(titles["Interests"], []string{"Climbing", "Swimming", "Running"}) ||
		!reflect.DeepEqual(titles["Awards"], []string{"Grant", "Medal"}) ||
		!reflect.DeepEqual(titles["Talks"], []string{"Design", "Workshop"}) {
		t.Fatal("saved items", titles)
	}
	d, after, restore := resumeState(t, e)
	if len(after) != len(versions)+1 || !reflect.DeepEqual(d.Trimmed, original.Trimmed) {
		t.Fatal("replay duplicated history or changed omissions")
	}
	var inline, lines, entries []string
	for _, unit := range d.Units {
		switch {
		case unit.ID == "summary" || unit.ID == "experience:1":
		case strings.HasPrefix(unit.ID, "custom-inline:"):
			inline = append(inline, unit.Text)
		case strings.HasPrefix(unit.ID, "custom-line:"):
			lines = append(lines, unit.Text)
		case strings.HasPrefix(unit.ID, "custom-entry:"):
			entries = append(entries, unit.Label+":"+unit.Text)
		default:
			t.Fatal("unexpected unit", unit)
		}
	}
	if len(d.Units) != 7 || !reflect.DeepEqual(inline, []string{"Climbing\nSwimming\nRunning"}) ||
		!reflect.DeepEqual(d.Units[:2], original.Units) ||
		!reflect.DeepEqual(lines, []string{"Grant", "Medal"}) ||
		!reflect.DeepEqual(entries, []string{"Design:Presented", "Workshop:Hosted"}) {
		t.Fatal("saved units", d.Units)
	}
	restore["change"] = map[string]string{"operation": "restore", "versionId": versions[0].ID}
	if r := postResume(t, e, token, "restore-sent-custom", restore); r.Code != 200 {
		t.Fatal("restore", r.Code, r.Body)
	}
	checkState("restore")
	restored, _, _ := resumeState(t, e)
	if !reflect.DeepEqual(restored.Units, before.Units) || !reflect.DeepEqual(restored.Trimmed, before.Trimmed) {
		t.Fatal("restore changed unrelated units or omissions")
	}
	if !reflect.DeepEqual(readCopy(), beforeCopy) {
		t.Fatal("restore did not recover the complete private copy")
	}
}
