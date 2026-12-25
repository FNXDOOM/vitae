//go:build integration

package api

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestProfileEntries(t *testing.T) {
	for _, section := range []string{"projects", "education"} {
		t.Run(section, func(t *testing.T) {
			testProfileEntrySection(t, section)
		})
	}
}

func testProfileEntrySection(t *testing.T, section string) {
	t.Helper()
	e := newTestAPI(t)
	db := e.database
	writeHeaders := bearer(e.issueToken(t, false))
	readHeaders := bearer(e.issueToken(t, true))
	path := profileEntriesPath(section, "profile-1")
	otherSection := "education"
	if section == "education" {
		otherSection = "projects"
	}

	seedProfileEntries(t, e, section)
	frozen := freezeProfileEntries(t, e)
	if !strings.Contains(frozen, "Original") {
		t.Fatal("missing seeded profile content in sent snapshot")
	}

	if got := e.request(t, "GET", path, nil, writeHeaders); got.Code != 404 {
		t.Fatalf("%s must default off: %d %s", section, got.Code, got.Body.String())
	}
	if got := e.request(t, "GET", profileEntriesPath(otherSection, "profile-1"), nil, writeHeaders); got.Code != 404 {
		t.Fatalf("%s flag must be independent: %d %s", otherSection, got.Code, got.Body.String())
	}
	setProfileEntryFlag(e, section, true)
	if got := e.request(t, "GET", path, nil, readHeaders); got.Code != 200 {
		t.Fatalf("read-only GET %s: %d %s", section, got.Code, got.Body.String())
	}

	// Enabling one collection must not expose or enable writes to the other.
	if got := e.request(t, "GET", profileEntriesPath(otherSection, "profile-1"), nil, writeHeaders); got.Code != 404 {
		t.Fatalf("%s flag must remain off: %d %s", otherSection, got.Code, got.Body.String())
	}
	profileEntryPost(t, e, otherSection, "profile-1", writeHeaders, "disabled-create", map[string]any{"action": "CREATE"}, 404, false)
	profileEntryPost(t, e, section, "profile-1", readHeaders, "readonly-create", map[string]any{"action": "CREATE"}, 403, false)

	first := readProfileEntryPage(t, e, section, "profile-1", writeHeaders, "")
	if first.ProfileID != "profile-1" || len(first.Items) != 25 || first.NextCursor == nil {
		t.Fatalf("first page = profile %q, items %d, cursor %v", first.ProfileID, len(first.Items), first.NextCursor)
	}
	if *first.NextCursor != profileEntryID(section, 24) {
		t.Fatalf("first page cursor = %q, want %q", *first.NextCursor, profileEntryID(section, 24))
	}
	for i, item := range first.Items {
		want := profileEntryID(section, i)
		if item["id"] != want {
			t.Fatalf("first page item %d = %v, want %q", i, item["id"], want)
		}
	}
	second := readProfileEntryPage(t, e, section, "profile-1", writeHeaders, *first.NextCursor)
	if len(second.Items) != 2 || second.Items[0]["id"] != profileEntryID(section, 25) || second.Items[1]["id"] != profileEntryID(section, 26) {
		t.Fatalf("second page items = %#v", second.Items)
	}
	if second.NextCursor != nil && *second.NextCursor != "" {
		t.Fatalf("last page cursor = %q, want empty", *second.NextCursor)
	}
	foreignPage := readProfileEntryPage(t, e, section, "profile-2", writeHeaders, "")
	if len(foreignPage.Items) != 1 || foreignPage.Items[0]["id"] != profileEntryID(section, 99) {
		t.Fatalf("profile isolation page = %#v", foreignPage.Items)
	}

	create := map[string]any{"action": "CREATE"}
	createdID := profileEntryPost(t, e, section, "profile-1", writeHeaders, "create-default", create, 200, false)
	if createdID == "" {
		t.Fatal("CREATE returned an empty id")
	}
	if replayedID := profileEntryPost(t, e, section, "profile-1", writeHeaders, "create-default", create, 200, true); replayedID != createdID {
		t.Fatalf("CREATE replay returned %q, want %q", replayedID, createdID)
	}
	if got, want := profileEntrySort(t, e, section, createdID), 27; got != want {
		t.Fatalf("default-order create sort = %d, want %d", got, want)
	}
	created := findProfileEntry(t, e, section, "profile-1", writeHeaders, createdID)
	for _, field := range []string{"startYear", "startMonth", "endYear", "endMonth"} {
		if value, exists := created[field]; !exists || value != nil {
			t.Fatalf("new entry %s = %#v, want null", field, value)
		}
	}

	orderKey := "projectOrder"
	if section == "education" {
		orderKey = "educationOrder"
	}
	db.Exec(`UPDATE "Profile" SET settings=`+db.JSONPlaceholder()+` WHERE id='profile-1'`, `{"`+orderKey+`":"manual"}`)
	manualID := profileEntryPost(t, e, section, "profile-1", writeHeaders, "create-manual", create, 200, false)
	if got, want := profileEntrySort(t, e, section, manualID), -1; got != want {
		t.Fatalf("manual-order create sort = %d, want %d", got, want)
	}

	entryID := profileEntryID(section, 0)
	initial := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID)
	revision, ok := initial["revision"].(string)
	if !ok || revision == "" {
		t.Fatal("listed entry has no revision")
	}
	if initial["id"] != entryID || initial["current"] != false {
		t.Fatalf("initial entry identity/state = %#v", initial)
	}
	for _, field := range []string{"startYear", "startMonth", "endYear", "endMonth"} {
		if initial[field] == nil {
			t.Fatalf("seeded date %s is unexpectedly null", field)
		}
	}
	if section == "projects" {
		if initial["name"] != "Project 00" || initial["link"] != "" || initial["bullets"] != "Original" ||
			!containsProfileEntryID(profileEntrySkillIDs(t, initial), "skill-main") {
			t.Fatalf("initial project fields = %#v", initial)
		}
	} else if initial["degree"] != "Degree 00" || initial["school"] != "School" || initial["notes"] != "Original" {
		t.Fatalf("initial education fields = %#v", initial)
	}

	// Omission must never clear a date. Only an explicit null does so.
	omittedDates := copyProfileEntry(initial)
	for _, field := range []string{"startYear", "startMonth", "endYear", "endMonth"} {
		delete(omittedDates, field)
	}
	setProfileEntryLabel(section, omittedDates, "Updated")
	omittedSave := map[string]any{"action": "SAVE", "entry": omittedDates}
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "save-omitted-dates", omittedSave, 400, false)
	afterOmitted := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID)
	if !reflect.DeepEqual(initial, afterOmitted) {
		t.Fatal("incomplete save changed the stored row")
	}

	// Link changes invalidate an otherwise-current project snapshot.
	if section == "projects" {
		staleLinks := copyProfileEntry(afterOmitted)
		db.Exec(`INSERT INTO "ProjectSkill" ("projectId","skillId") VALUES ('project-000','skill-second')`)
		profileEntryPost(t, e, section, "profile-1", writeHeaders, "save-stale-links", map[string]any{
			"action": "SAVE", "entry": staleLinks,
		}, 409, false)
		afterOmitted = findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID)
	}

	explicitNullDates := copyProfileEntry(afterOmitted)
	setProfileEntryLabel(section, explicitNullDates, "Updated")
	explicitNullDates["startYear"] = nil
	explicitNullDates["startMonth"] = nil
	explicitNullDates["endYear"] = nil
	explicitNullDates["endMonth"] = nil
	explicitNullDates["current"] = true
	explicitSave := map[string]any{"action": "SAVE", "entry": explicitNullDates}
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "save-null-dates", explicitSave, 204, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "save-null-dates", explicitSave, 204, true)
	afterNulls := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID)
	if afterNulls["current"] != true {
		t.Fatalf("current = %#v, want true", afterNulls["current"])
	}
	for _, field := range []string{"startYear", "startMonth", "endYear", "endMonth"} {
		if value, exists := afterNulls[field]; !exists || value != nil {
			t.Fatalf("explicit null date %s = %#v, want null", field, value)
		}
	}
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "save-stale-revision", map[string]any{
		"action": "SAVE", "entry": afterOmitted,
	}, 409, false)

	for _, invalid := range invalidProfileEntrySnapshots(section, afterNulls) {
		profileEntryPost(t, e, section, "profile-1", writeHeaders, "invalid-"+invalid.name, map[string]any{
			"action": "SAVE", "entry": invalid.entry,
		}, 400, false)
	}
	profileEntryPost(t, e, section, "profile-2", writeHeaders, "save-wrong-profile", map[string]any{
		"action": "SAVE", "entry": afterNulls,
	}, 409, false)

	var deletedSkillID string
	if section == "projects" {
		deletedSkillID = testProjectEntrySkills(t, e, writeHeaders, entryID, afterNulls)
	}

	removedEntry := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID)
	remove := map[string]any{"action": "REMOVE", "entry": removedEntry}
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-and-restore", remove, 204, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-and-restore", remove, 204, true)
	if _, found := findProfileEntryIfPresent(t, e, section, "profile-1", writeHeaders, entryID); found {
		t.Fatal("REMOVE retained the entry")
	}

	if section == "projects" {
		db.Exec(`DELETE FROM "Skill" WHERE id=?`, deletedSkillID)
	}
	otherToken := bearer(e.issueToken(t, false))
	restore := map[string]any{"action": "RESTORE", "entry": removedEntry}
	profileEntryPost(t, e, section, "profile-1", otherToken, "remove-and-restore", restore, 409, false)
	profileEntryPost(t, e, section, "profile-2", writeHeaders, "remove-and-restore", restore, 409, false)
	tampered := copyProfileEntry(removedEntry)
	setProfileEntryLabel(section, tampered, "Tampered")
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-and-restore", map[string]any{
		"action": "RESTORE", "entry": tampered,
	}, 409, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-and-restore", restore, 204, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-and-restore", restore, 204, true)

	restored := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID)
	if restored["revision"] == removedEntry["revision"] {
		t.Fatal("RESTORE did not issue a fresh revision")
	}
	if got, want := profileEntrySort(t, e, section, entryID), 28; got != want {
		t.Fatalf("restored sort = %d, want append position %d", got, want)
	}
	if section == "projects" {
		ids := profileEntrySkillIDs(t, restored)
		if containsProfileEntryID(ids, deletedSkillID) || !containsProfileEntryID(ids, "skill-main") || !containsProfileEntryID(ids, "skill-second") {
			t.Fatalf("restored project skill ids = %v", ids)
		}
	}

	if got := frozenProfileEntries(t, e); got != frozen {
		t.Fatal("editing profile entries rewrote a frozen sent snapshot")
	}
}

func testProjectEntrySkills(t *testing.T, e *testAPI, headers map[string]string, id string, snapshot map[string]any) string {
	t.Helper()
	link := map[string]any{
		"action":   "LINK",
		"entry":    snapshot,
		"skillId":  "skill-third",
		"attached": true,
	}
	profileEntryPost(t, e, "projects", "profile-1", headers, "link-disabled", link, 404, false)
	e.server.config.ProfileSkills = true
	choices := readProfileEntryPage(t, e, "projects", "profile-1", headers, "")
	reader := bearer(e.issueToken(t, true))
	if len(choices.Skills) != 3 || len(readProfileEntryPage(t, e, "projects", "profile-1", reader, "").Skills) != 0 ||
		len(readProfileEntryPage(t, e, "projects", "profile-1", headers, *choices.NextCursor).Skills) != 0 {
		t.Fatal("wrong skill choice scope or pagination")
	}
	profileEntryPost(t, e, "projects", "profile-1", headers, "link-skill", link, 204, false)
	profileEntryPost(t, e, "projects", "profile-1", headers, "link-skill", link, 204, true)
	profileEntryPost(t, e, "projects", "profile-1", headers, "link-stale", link, 409, false)
	linked := findProfileEntry(t, e, "projects", "profile-1", headers, id)
	if !containsProfileEntryID(profileEntrySkillIDs(t, linked), "skill-third") {
		t.Fatal("LINK did not attach the skill")
	}

	attach := map[string]any{"action": "ATTACH", "entry": linked, "name": "Portable"}
	e.server.config.ProfileSkills = false
	profileEntryPost(t, e, "projects", "profile-1", headers, "attach-disabled", attach, 404, false)
	e.server.config.ProfileSkills = true
	profileEntryPost(t, e, "projects", "profile-1", headers, "attach-invalid-name", map[string]any{
		"action": "ATTACH", "entry": linked, "name": strings.Repeat("😀", 51),
	}, 400, false)
	profileEntryPost(t, e, "projects", "profile-1", headers, "attach-new-skill", attach, 204, false)
	profileEntryPost(t, e, "projects", "profile-1", headers, "attach-new-skill", attach, 204, true)
	var attachedSkillID string
	if err := e.database.DB.QueryRow(`SELECT id FROM "Skill" WHERE "profileId"='profile-1' AND name='Portable'`).Scan(&attachedSkillID); err != nil {
		t.Fatal(err)
	}

	latest := findProfileEntry(t, e, "projects", "profile-1", headers, id)
	profileEntryPost(t, e, "projects", "profile-1", headers, "link-foreign-skill", map[string]any{
		"action": "LINK", "entry": latest, "skillId": "skill-foreign", "attached": true,
	}, 409, false)
	profileEntryPost(t, e, "projects", "profile-1", headers, "detach-skill", map[string]any{
		"action": "LINK", "entry": latest, "skillId": "skill-third", "attached": false,
	}, 204, false)
	detached := findProfileEntry(t, e, "projects", "profile-1", headers, id)
	if containsProfileEntryID(profileEntrySkillIDs(t, detached), "skill-third") {
		t.Fatal("LINK did not detach the skill")
	}
	if !containsProfileEntryID(profileEntrySkillIDs(t, detached), attachedSkillID) {
		t.Fatal("ATTACH did not link the created skill")
	}
	return attachedSkillID
}

type profileEntryPage struct {
	ProfileID  string                   `json:"profileId"`
	Items      []map[string]any         `json:"items"`
	NextCursor *string                  `json:"nextCursor"`
	Skills     []domain.ExperienceSkill `json:"skills"`
}

type invalidProfileEntry struct {
	name  string
	entry map[string]any
}

func invalidProfileEntrySnapshots(section string, source map[string]any) []invalidProfileEntry {
	type fieldCase struct {
		name  string
		field string
		value any
	}
	tests := []fieldCase{
		{name: "invalid-current", field: "current", value: "yes"},
		{name: "invalid-start-year", field: "startYear", value: 1899},
		{name: "invalid-start-month", field: "startMonth", value: 13},
	}
	if section == "projects" {
		tests = append(tests,
			fieldCase{"long-name", "name", strings.Repeat("x", 201)},
			fieldCase{"long-link", "link", strings.Repeat("x", 501)},
			fieldCase{"long-bullets", "bullets", strings.Repeat("x", 10001)},
			fieldCase{"duplicate-links", "skillIds", []string{"skill-main", "skill-main"}},
			fieldCase{"null-links", "skillIds", nil},
		)
	} else {
		tests = append(tests,
			fieldCase{"long-degree", "degree", strings.Repeat("x", 201)},
			fieldCase{"long-school", "school", strings.Repeat("x", 201)},
			fieldCase{"long-notes", "notes", strings.Repeat("x", 5001)},
			fieldCase{"unexpected-links", "skillIds", []string{}},
		)
	}
	out := make([]invalidProfileEntry, 0, len(tests))
	for _, test := range tests {
		entry := copyProfileEntry(source)
		entry[test.field] = test.value
		out = append(out, invalidProfileEntry{name: test.name, entry: entry})
	}
	return out
}

func seedProfileEntries(t *testing.T, e *testAPI, section string) {
	t.Helper()
	db := e.database
	for i := 0; i < 27; i++ {
		id := profileEntryID(section, i)
		if section == "projects" {
			db.Exec(`INSERT INTO "Project" (
				id,"profileId",name,link,"startYear","startMonth","endYear","endMonth","current",bullets,sort,"updatedAt"
			) VALUES (?,?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP)`,
				id, "profile-1", fmt.Sprintf("Project %02d", i), "", 2020, 1, 2021, 2, false, "Original", i)
		} else {
			db.Exec(`INSERT INTO "Education" (
				id,"profileId",degree,school,"startYear","startMonth","endYear","endMonth","current",notes,sort,"updatedAt"
			) VALUES (?,?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP)`,
				id, "profile-1", fmt.Sprintf("Degree %02d", i), "School", 2020, 1, 2021, 2, false, "Original", i)
		}
	}
	if section == "projects" {
		db.Exec(`INSERT INTO "Project" (id,"profileId",name,sort,"updatedAt") VALUES ('project-099','profile-2','Foreign project',99,CURRENT_TIMESTAMP)`)
		db.Exec(`INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt") VALUES
			('skill-main','profile-1','Main','',0,CURRENT_TIMESTAMP),
			('skill-second','profile-1','Second','',1,CURRENT_TIMESTAMP),
			('skill-third','profile-1','Third','',2,CURRENT_TIMESTAMP),
			('skill-foreign','profile-2','Foreign','',0,CURRENT_TIMESTAMP)`)
		db.Exec(`INSERT INTO "ProjectSkill" ("projectId","skillId") VALUES ('project-000','skill-main')`)
		return
	}
	db.Exec(`INSERT INTO "Education" (id,"profileId",degree,school,sort,"updatedAt") VALUES ('education-099','profile-2','Foreign degree','Other school',99,CURRENT_TIMESTAMP)`)
}

func freezeProfileEntries(t *testing.T, e *testAPI) string {
	t.Helper()
	e.database.Exec(`UPDATE "Application" SET "profileId"='profile-1' WHERE id='app-other'`)
	_, err := e.database.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID:     "app-other",
		ProfileID:         "profile-1",
		To:                domain.StatusSent,
		ExpectedUpdatedAt: e.database.Now.Add(-24 * time.Hour),
		Now:               e.database.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return frozenProfileEntries(t, e)
}

func frozenProfileEntries(t *testing.T, e *testAPI) string {
	t.Helper()
	var frozen string
	if err := e.database.DB.QueryRow(`SELECT CAST(frozen AS TEXT) FROM "Application" WHERE id='app-other'`).Scan(&frozen); err != nil {
		t.Fatal(err)
	}
	return frozen
}

func setProfileEntryFlag(e *testAPI, section string, enabled bool) {
	switch section {
	case "projects":
		e.server.config.ProfileProjects = enabled
	case "education":
		e.server.config.ProfileEducation = enabled
	}
}

func profileEntriesPath(section, profileID string) string {
	return "/api/mobile/v1/profile/" + section + "?profileId=" + profileID
}

func profileEntryID(section string, index int) string {
	prefix := "project"
	if section == "education" {
		prefix = "education"
	}
	return fmt.Sprintf("%s-%03d", prefix, index)
}

func readProfileEntryPage(t *testing.T, e *testAPI, section, profileID string, headers map[string]string, after string) profileEntryPage {
	t.Helper()
	path := profileEntriesPath(section, profileID)
	if after != "" {
		path += "&after=" + after
	}
	response := e.request(t, "GET", path, nil, headers)
	if response.Code != 200 {
		t.Fatalf("GET %s: %d %s", path, response.Code, response.Body.String())
	}
	page := decodeBody[profileEntryPage](t, response)
	if page.Items == nil {
		t.Fatalf("GET %s returned nil items", path)
	}
	return page
}

func findProfileEntry(t *testing.T, e *testAPI, section, profileID string, headers map[string]string, id string) map[string]any {
	t.Helper()
	entry, found := findProfileEntryIfPresent(t, e, section, profileID, headers, id)
	if !found {
		t.Fatalf("entry %q not found in %s for %s", id, section, profileID)
	}
	return entry
}

func findProfileEntryIfPresent(t *testing.T, e *testAPI, section, profileID string, headers map[string]string, id string) (map[string]any, bool) {
	t.Helper()
	cursor := ""
	for pageNumber := 0; pageNumber < 100; pageNumber++ {
		page := readProfileEntryPage(t, e, section, profileID, headers, cursor)
		for _, entry := range page.Items {
			if entry["id"] == id {
				return entry, true
			}
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			return nil, false
		}
		if *page.NextCursor == cursor {
			t.Fatalf("%s cursor did not advance: %q", section, cursor)
		}
		cursor = *page.NextCursor
	}
	t.Fatalf("%s pagination exceeded guard", section)
	return nil, false
}

func profileEntryPost(
	t *testing.T,
	e *testAPI,
	section, profileID string,
	headers map[string]string,
	key string,
	body any,
	want int,
	replayed bool,
) string {
	t.Helper()
	headers["Idempotency-Key"] = "profile-entry-" + section + "-" + key
	response := e.request(t, "POST", profileEntriesPath(section, profileID), body, headers)
	gotReplay := response.Header().Get("Idempotency-Replayed") == "true"
	if response.Code != want || gotReplay != replayed {
		t.Fatalf("%s %s: want %d replay=%t, got %d replay=%t body=%s", section, key, want, replayed, response.Code, gotReplay, response.Body.String())
	}
	if want != 200 {
		return ""
	}
	result := decodeBody[map[string]string](t, response)
	return result["id"]
}

func profileEntrySort(t *testing.T, e *testAPI, section, id string) int {
	t.Helper()
	table := `"Project"`
	if section == "education" {
		table = `"Education"`
	}
	var sort int
	if err := e.database.DB.QueryRow(`SELECT sort FROM `+table+` WHERE id=$1`, id).Scan(&sort); err != nil {
		t.Fatalf("read %s sort: %v", id, err)
	}
	return sort
}

func copyProfileEntry(entry map[string]any) map[string]any {
	copy := make(map[string]any, len(entry))
	for key, value := range entry {
		copy[key] = value
	}
	return copy
}

func setProfileEntryLabel(section string, entry map[string]any, value string) {
	if section == "projects" {
		entry["name"] = value
	} else {
		entry["degree"] = value
	}
}

func profileEntrySkillIDs(t *testing.T, entry map[string]any) []string {
	t.Helper()
	raw, ok := entry["skillIds"].([]any)
	if !ok {
		t.Fatalf("project skillIds has type %T", entry["skillIds"])
	}
	ids := make([]string, 0, len(raw))
	for _, value := range raw {
		id, ok := value.(string)
		if !ok {
			t.Fatalf("project skill id has type %T", value)
		}
		ids = append(ids, id)
	}
	return ids
}

func containsProfileEntryID(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
