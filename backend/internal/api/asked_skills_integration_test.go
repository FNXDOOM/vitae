//go:build integration

package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestProfileAskedSkills(t *testing.T) {
	e := newTestAPI(t)
	db := e.database
	const path = "/api/mobile/v1/profile/asked-skills?profileId="
	const url = path + "profile-1"
	writer := bearer(e.issueToken(t, false))
	reader := bearer(e.issueToken(t, true))
	if response := e.request(t, "GET", url, nil, writer); response.Code != 404 {
		t.Fatalf("disabled GET: %d", response.Code)
	}
	if response := e.request(t, "POST", url, map[string]any{}, writer); response.Code != 404 {
		t.Fatalf("disabled POST: %d", response.Code)
	}
	e.server.config.ProfileAskedSkills = true

	db.Exec(`UPDATE "Profile" SET settings=`+db.JSONPlaceholder()+` WHERE id='profile-1'`,
		`{"baseThemeId":"paper","custom":{"retained":true},"unrelated":17,"gapsDismissed":"[]","gapsNotHere":"[]"}`)
	db.Exec(`UPDATE "Profile" SET settings=`+db.JSONPlaceholder()+` WHERE id='profile-2'`,
		`{"baseThemeId":"rose","unrelated":"other-profile"}`)
	db.Exec(`INSERT INTO "Experience" (id,"profileId",role,company,volunteering,bullets,sort,"updatedAt") VALUES
		('r1','profile-1','Platform engineer','Paid Co',false,'',0,?),
		('volunteer','profile-1','Volunteer','Community',true,'',1,?),
		('foreign-role','profile-2','Engineer','Other Co',false,'',0,?)`,
		db.Now, db.Now, db.Now)

	frozen := freezeProfileEntries(t, e)
	match := `{"items":[
		{"requirement":"Kubernetes","result":"gap","skill":null,"experienceIds":[],"note":null,"mustHave":true,"addable":"Kubernetes"},
		{"requirement":"k8s clusters","result":"gap","skill":null,"experienceIds":[],"note":null,"mustHave":true,"addable":"k8s"}
	]}`
	for i := 0; i < 5; i++ {
		at := db.Now.Add(-time.Duration(i) * time.Hour)
		db.Exec(`INSERT INTO "Application" (id,"profileId",company,"awaitingReview","match","createdAt","updatedAt")
			VALUES (?,'profile-1',?,false,`+db.JSONPlaceholder()+`,?,?)`,
			fmt.Sprintf("asked-%d", i), fmt.Sprintf("Employer %d", i), match, at, at)
	}
	stamp := db.Now.Add(-time.Hour)
	db.Exec(`INSERT INTO "Application" (id,"profileId",company,"awaitingReview","match","createdAt","updatedAt")
		VALUES ('asked-review','profile-1','Review Co',true,`+db.JSONPlaceholder()+`,?,?),
		('asked-old','profile-1','Old Co',false,`+db.JSONPlaceholder()+`,?,?),
		('asked-foreign','profile-2','Other Co',false,`+db.JSONPlaceholder()+`,?,?)`,
		match, db.Now, db.Now, match, db.Now.Add(-91*24*time.Hour), db.Now.Add(-91*24*time.Hour),
		`{"items":[{"requirement":"Terraform","result":"gap","skill":null,"experienceIds":[],"note":null,"addable":"Terraform"}]}`,
		stamp, stamp)

	type view struct {
		ProfileID string `json:"profileId"`
		Revision  string `json:"revision"`
		Postings  int    `json:"postings"`
		Items     []struct {
			Key       string   `json:"key"`
			Name      string   `json:"name"`
			Count     int      `json:"count"`
			Covered   bool     `json:"covered"`
			Companies []string `json:"companies"`
		} `json:"items"`
		Roles []struct {
			ID        string `json:"id"`
			Label     string `json:"label"`
			PromptKey string `json:"promptKey"`
		} `json:"roles"`
	}
	read := func(profileID string, headers map[string]string) view {
		t.Helper()
		response := e.request(t, "GET", path+profileID, nil, headers)
		if response.Code != 200 {
			t.Fatalf("GET %s: %d %s", profileID, response.Code, response.Body.String())
		}
		got := decodeBody[view](t, response)
		if got.ProfileID != profileID || len(got.Revision) != 64 ||
			strings.Trim(got.Revision, "0123456789abcdef") != "" || got.Items == nil || got.Roles == nil {
			t.Fatalf("invalid asked-skills response: %#v", got)
		}
		return got
	}
	post := func(headers map[string]string, key string, body any, want int, replay bool) {
		t.Helper()
		h := map[string]string{
			"Authorization":   headers["Authorization"],
			"Idempotency-Key": "asked-skills-" + key,
		}
		response := e.request(t, "POST", url, body, h)
		gotReplay := response.Header().Get("Idempotency-Replayed") == "true"
		if response.Code != want || gotReplay != replay {
			t.Fatalf("%s: want %d replay=%t, got %d replay=%t body=%s",
				key, want, replay, response.Code, gotReplay, response.Body.String())
		}
	}

	first := read("profile-1", writer)
	if first.Postings != 5 || len(first.Items) != 1 || first.Items[0].Key != "kubernetes" ||
		first.Items[0].Name != "Kubernetes" || first.Items[0].Count != 5 || first.Items[0].Covered ||
		strings.Join(first.Items[0].Companies, ",") != "Employer 0,Employer 1,Employer 2" ||
		len(first.Roles) != 1 || first.Roles[0].ID != "r1" || first.Roles[0].Label == "" ||
		first.Roles[0].PromptKey != "kubernetes" {
		t.Fatalf("unexpected initial view: %#v", first)
	}
	if read("profile-1", reader).Revision != first.Revision {
		t.Fatal("read-only token could not read current view")
	}
	post(reader, "readonly", map[string]any{"revision": first.Revision, "action": "HIDE", "key": "kubernetes", "on": true}, 403, false)

	for _, bad := range []struct {
		key  string
		body map[string]any
	}{
		{"unknown-field", map[string]any{"revision": first.Revision, "action": "HIDE", "key": "kubernetes", "on": true, "extra": true}},
		{"bad-add", map[string]any{"revision": first.Revision, "action": "ADD", "key": "kubernetes", "on": true}},
		{"missing-role", map[string]any{"revision": first.Revision, "action": "NOT_HERE", "key": "kubernetes", "on": true}},
		{"long-did", map[string]any{"revision": first.Revision, "action": "ADD", "key": "kubernetes", "roleId": "r1", "did": strings.Repeat("x", 501)}},
	} {
		post(writer, bad.key, bad.body, 400, false)
	}
	post(writer, "foreign-role", map[string]any{
		"revision": first.Revision, "action": "ADD", "key": "kubernetes", "roleId": "foreign-role", "did": "Ran clusters",
	}, 409, false)
	post(writer, "volunteer", map[string]any{"revision": first.Revision, "action": "ADD", "key": "kubernetes", "roleId": "volunteer", "did": ""}, 409, false)

	hide := map[string]any{"revision": first.Revision, "action": "HIDE", "key": "kubernetes", "on": true}
	post(writer, "hide", hide, 204, false)
	post(writer, "hide", hide, 204, true)
	hidden := read("profile-1", writer)
	if hidden.Revision == first.Revision || len(hidden.Items) != 0 {
		t.Fatalf("hide did not persist: %#v", hidden)
	}
	hide["revision"], hide["on"] = hidden.Revision, false
	post(writer, "unhide", hide, 204, false)
	unhidden := read("profile-1", writer)
	if len(unhidden.Items) != 1 || unhidden.Items[0].Key != "kubernetes" {
		t.Fatalf("undo hide did not restore suggestion: %#v", unhidden)
	}

	notHere := map[string]any{"revision": unhidden.Revision, "action": "NOT_HERE", "key": "kubernetes", "roleId": "r1", "on": true}
	post(writer, "not-here", notHere, 204, false)
	notHereView := read("profile-1", writer)
	if notHereView.Roles[0].PromptKey != "" {
		t.Fatalf("not-here did not clear role prompt: %#v", notHereView.Roles)
	}
	notHere["revision"], notHere["on"] = notHereView.Revision, false
	post(writer, "undo-not-here", notHere, 204, false)
	ready := read("profile-1", writer)
	if ready.Roles[0].PromptKey != "kubernetes" {
		t.Fatalf("undo not-here did not restore prompt: %#v", ready.Roles)
	}

	add := map[string]any{"revision": ready.Revision, "action": "ADD", "key": "kubernetes", "roleId": "r1", "did": "  Ran clusters  "}
	db.Exec(`UPDATE "Experience" SET bullets=?,"updatedAt"=? WHERE id='r1'`, strings.Repeat("a", 10000), db.Now.Add(time.Hour))
	post(writer, "add", add, 409, false)
	add["revision"] = read("profile-1", writer).Revision
	post(writer, "add", add, 409, false)
	var remaining int
	if err := db.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM "ExperienceSkill")+(SELECT COUNT(*) FROM "Skill")`).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("failed append leaked a skill or link: %d %v", remaining, err)
	}
	db.Exec(`UPDATE "Experience" SET bullets='Existing  ',"updatedAt"=? WHERE id='r1'`, db.Now.Add(2*time.Hour))
	add["revision"] = read("profile-1", writer).Revision
	post(writer, "add", add, 204, false)
	post(writer, "add", add, 204, true)
	added := read("profile-1", writer)
	if len(added.Items) != 1 || !added.Items[0].Covered {
		t.Fatalf("added skill did not become covered: %#v", added)
	}
	mismatch := map[string]string{"Authorization": writer["Authorization"], "Idempotency-Key": "asked-skills-add"}
	if response := e.request(t, "POST", url, map[string]any{
		"revision": added.Revision, "action": "ADD", "key": "kubernetes", "roleId": "r1", "did": "Changed line",
	}, mismatch); response.Code != 409 {
		t.Fatalf("idempotency-key mismatch: %d %s", response.Code, response.Body.String())
	}
	post(writer, "stale", map[string]any{"revision": first.Revision, "action": "HIDE", "key": "kubernetes", "on": true}, 409, false)
	var skills, links, bullets int
	if err := db.DB.QueryRow(`SELECT
		(SELECT COUNT(*) FROM "Skill" WHERE "profileId"='profile-1' AND lower(name)='kubernetes'),
		(SELECT COUNT(*) FROM "ExperienceSkill" WHERE "experienceId"='r1'),
		(SELECT COUNT(*) FROM "Experience" WHERE id='r1' AND bullets='Existing
Ran clusters')`).Scan(&skills, &links, &bullets); err != nil ||
		skills != 1 || links != 1 || bullets != 1 {
		t.Fatalf("add was not persisted exactly once: skills=%d links=%d bullets=%d err=%v", skills, links, bullets, err)
	}

	other := read("profile-2", writer)
	if other.Postings != 1 || len(other.Items) != 0 ||
		len(other.Roles) != 1 || other.Roles[0].ID != "foreign-role" {
		t.Fatalf("profile isolation failed: %#v", other)
	}
	settingsText := ""
	if err := db.DB.QueryRow(`SELECT CAST(settings AS TEXT) FROM "Profile" WHERE id='profile-1'`).Scan(&settingsText); err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(settingsText), &settings); err != nil {
		t.Fatal(err)
	}
	custom, ok := settings["custom"].(map[string]any)
	if settings["baseThemeId"] != "paper" || settings["unrelated"] != float64(17) || !ok ||
		custom["retained"] != true || settings["gapsDismissed"] != "[]" || settings["gapsNotHere"] != "[]" {
		t.Fatalf("asked-skills write lost unrelated profile settings: %#v", settings)
	}
	if frozenProfileEntries(t, e) != frozen {
		t.Fatal("asked skill edit rewrote sent snapshot")
	}
	e.server.config.ProfileAskedSkills = false
	if response := e.request(t, "GET", url, nil, writer); response.Code != 404 {
		t.Fatalf("disabled GET after writes: %d", response.Code)
	}
}

func TestAskedSkillSources(t *testing.T) {
	e := newTestAPI(t)
	db := e.database
	e.server.config.ProfileAskedSkills = true
	token := e.issueToken(t, false)
	const path = "/api/mobile/v1/profile/asked-skills?profileId=profile-1"
	read := func() domain.AskedSkills {
		t.Helper()
		r := e.request(t, "GET", path, nil, bearer(token))
		if r.Code != 200 {
			t.Fatalf("demand GET %d", r.Code)
		}
		return decodeBody[domain.AskedSkills](t, r)
	}
	for _, suffix := range []string{"&profileId=profile-2", "&after=123", "&section=experience"} {
		if r := e.request(t, "GET", path+suffix, nil, bearer(token)); r.Code != 400 {
			t.Fatalf("query %s: %d", suffix, r.Code)
		}
	}
	// A legacy profile-less application contributes to the first profile.
	// The extracted requirement still counts if the match is malformed.
	now := db.Now.Format(time.RFC3339Nano)
	db.Exec(`INSERT INTO "Application" (id,"profileId",company,"match",extracted,"createdAt","updatedAt") VALUES
		('legacy',NULL,'Legacy','{}',`+db.JSONPlaceholder()+`,?,?),
		('linked','profile-1','Linked',`+db.JSONPlaceholder()+`,NULL,?,?)`,
		`{"title":null,"company":null,"role":null,"location":null,"mode":null,"salary":null,"deadline":null,"asksForReferences":false,"language":null,"requirements":[{"text":"French","kind":"skill","skill":"French","years":null,"language":null}]}`, now, now,
		`{"items":[{"requirement":"Operations","result":"gap","skill":null,"note":null,"experienceIds":[],"addable":"K8s"}]}`, now, now)
	db.Exec(`INSERT INTO "Language" (id,name,level) VALUES ('shared','French','B1')`)
	db.Exec(`INSERT INTO "KnownGap" (id,"applicationId",requirement) VALUES ('known','linked','Operations')`)
	db.Exec(`INSERT INTO "Experience" (id,"profileId",role,"current",sort,"updatedAt") VALUES
		('past','profile-1','Previous',false,0,?),('current','profile-1','Current',true,1,?)`, now, now)
	score := `{"factors":[],"cap":null,"requirements":[{"text":"Platform","mustHave":true,"covered":false,"skill":"Kubernetes","evidence":null},{"text":"Design","mustHave":true,"covered":false,"skill":"Design","evidence":null}]}`
	for i := 0; i < 6; i++ {
		id := fmt.Sprintf("posting-%d", i)
		var saved, app any = now, nil
		if i == 0 {
			saved, app = nil, "linked"
		}
		if i == 5 {
			saved = nil
		}
		at := db.Now.Add(-90 * 24 * time.Hour)
		if i == 4 {
			at = at.Add(-time.Millisecond)
		}
		db.Exec(`INSERT INTO "Posting" (id,source,"externalId",company,"savedAt","applicationId","updatedAt") VALUES (?,'portal',?,'Studio',?,?,?)`, id, id, saved, app, now)
		db.Exec(`INSERT INTO "PostingScore" (source,"externalId","profileId",score,reasons,"redFlags","scoredWith",breakdown,"updatedAt")
			VALUES ('portal',?,'profile-1',80,'[]','[]','test',`+db.JSONPlaceholder()+`,?)`, id, score, at.Format(time.RFC3339Nano))
	}
	view := read()
	if view.Postings != 5 || len(view.Items) != 2 || view.Items[0].Name != "Design" || view.Items[0].Count != 4 || view.Items[1].Name != "French" ||
		!view.Items[1].Covered || len(view.Roles) != 2 || view.Roles[0].ID != "current" || view.Roles[0].PromptKey != "design" {
		t.Fatalf("wrong scope, cutoff, ordering or coverage: %+v", view)
	}
	db.Exec(`DELETE FROM "KnownGap" WHERE id='known'`)
	shown := read()
	if len(shown.Items) != 3 || shown.Items[1].Key != "kubernetes" || shown.Items[1].Count != 4 {
		t.Fatalf("application counted twice or gap not restored: %+v", shown)
	}
	results := make(chan int, 2)
	for i := 0; i < 2; i++ {
		go func() {
			h := bearer(token)
			h["Idempotency-Key"] = fmt.Sprintf("competing-asked-skill-%d", i)
			results <- e.request(t, "POST", path, map[string]any{"revision": shown.Revision, "action": "ADD", "key": "design", "roleId": "current", "did": "Created designs"}, h).Code
		}()
	}
	a, b := <-results, <-results
	if !(a == 204 && b == 409 || a == 409 && b == 204) {
		t.Fatalf("competing skill additions: %d %d", a, b)
	}
	var bullets string
	if err := db.DB.QueryRow(`SELECT bullets FROM "Experience" WHERE id='current'`).Scan(&bullets); err != nil || bullets != "Created designs" {
		t.Fatalf("lost or repeated evidence: %q %v", bullets, err)
	}
}
