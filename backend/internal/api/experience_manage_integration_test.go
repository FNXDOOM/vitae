//go:build integration

package api

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestExperienceManagement(t *testing.T) {
	e := newTestAPI(t)
	db := e.database
	h, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	const endpoint = "/api/mobile/v1/profile/experience/manage?profileId="
	const path = endpoint + "profile-1"
	post := func(key string, body any, status int, replay bool) string {
		t.Helper()
		h["Idempotency-Key"] = "test-experience-" + key
		r := e.request(t, "POST", path, body, h)
		if r.Code != status || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("%s: want %d replay=%t, got %d %s", key, status, replay, r.Code, r.Body.String())
		}
		if status == 200 {
			return decodeBody[map[string]string](t, r)["id"]
		}
		return ""
	}
	create := map[string]any{"action": "CREATE", "volunteering": false}
	post("new", create, 404, false)
	e.server.config.ProfileExperience = true
	post("new", create, 404, false)
	e.server.config.ExperienceManage = true
	reader["Idempotency-Key"] = "test-experience-reader"
	if e.request(t, "POST", path, create, reader).Code != 403 {
		t.Fatal("reader created role")
	}
	if e.request(t, "GET", path+"&id=existing", nil, reader).Code != 403 {
		t.Fatal("management details available to read-only device")
	}
	post("new", map[string]any{"action": "CREATE"}, 400, false)
	post("new", map[string]any{"action": "CREATE", "volunteering": false, "name": "Unexpected"}, 400, false)
	db.Exec(`INSERT INTO "Experience" (id,"profileId",role,sort,"updatedAt") VALUES ('existing','profile-1','Original',5,?),('other','profile-2','Other',99,?)`, db.Now, db.Now)
	id := post("new", create, 200, false)
	if id == "" || post("new", create, 200, true) != id {
		t.Fatal("created role lost on replay")
	}
	checkSort := func(id string, want int) {
		t.Helper()
		var sort int
		if err := db.DB.QueryRow(`SELECT sort FROM "Experience" WHERE id=$1`, id).Scan(&sort); err != nil || sort != want {
			t.Fatalf("sort=%d want=%d err=%v", sort, want, err)
		}
	}
	checkSort(id, 6)
	db.Exec(`UPDATE "Profile" SET settings=`+db.JSONPlaceholder()+` WHERE id='profile-1'`, `{"experienceOrder":"manual","unrelated":42}`)
	create["volunteering"] = true
	post("new", create, 409, false)
	volunteerID := post("manual", create, 200, false)
	checkSort(volunteerID, 4)
	read := func(id string) map[string]any {
		t.Helper()
		r := e.request(t, "GET", path+"&id="+id, nil, h)
		if r.Code != 200 {
			t.Fatalf("details %d %s", r.Code, r.Body.String())
		}
		return decodeBody[map[string]any](t, r)
	}
	if read(volunteerID)["entry"].(map[string]any)["volunteering"] != true {
		t.Fatal("lost volunteer flag")
	}
	if e.request(t, "GET", path+"&id=other", nil, h).Code != 404 || e.request(t, "GET", path+"&id=existing&id=other", nil, h).Code != 400 {
		t.Fatal("invalid role scope")
	}
	row := read("existing")["entry"].(map[string]any)
	move := map[string]any{"action": "VOLUNTEER", "id": "existing", "revision": row["revision"], "volunteering": true}
	post("move", move, 204, false)
	post("move", move, 204, true)
	post("stale", move, 409, false)
	move["id"] = "other"
	post("scope", move, 409, false)
	checkSort("existing", 5)
	db.Exec(`INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt") VALUES ('design','profile-1','Design','Studio',4,?),('foreign','profile-2','Rust','',7,?)`, db.Now, db.Now)
	change := func(action string) map[string]any {
		t.Helper()
		state := read("existing")
		entry := state["entry"].(map[string]any)
		if entry["role"] != "Original" || entry["volunteering"] != true {
			t.Fatal("role overwritten")
		}
		if action == "REMOVE" {
			return map[string]any{"action": action, "entry": entry, "skillIds": state["skillIds"]}
		}
		return map[string]any{"action": action, "id": "existing", "revision": entry["revision"], "skillIds": state["skillIds"]}
	}
	attach := change("ATTACH")
	attach["name"] = " design "
	post("attach", attach, 404, false)
	if len(read("existing")["skills"].([]any)) != 0 {
		t.Fatal("disabled skill list")
	}
	e.server.config.ProfileSkills = true
	post("attach", attach, 204, false)
	post("attach", attach, 204, true)
	state := read("existing")
	if len(state["skills"].([]any)) != 1 || state["skillIds"].([]any)[0] != "design" {
		t.Fatal("case or profile scope")
	}
	var group string
	if err := db.DB.QueryRow(`SELECT "group" FROM "Skill" WHERE id='design'`).Scan(&group); err != nil || group != "Studio" {
		t.Fatal("existing group changed", err)
	}
	link := change("LINK")
	link["skillId"], link["attached"] = "foreign", true
	post("foreign", link, 409, false)
	link["skillId"], link["attached"] = "design", false
	post("detach", link, 204, false)
	if len(read("existing")["skillIds"].([]any)) != 0 {
		t.Fatal("detach failed")
	}
	link = change("LINK")
	link["skillId"], link["attached"] = "design", true
	post("link", link, 204, false)
	attach = change("ATTACH")
	attach["name"] = strings.Repeat("😀", 51)
	post("invalid", attach, 400, false)
	attach["name"] = "Writing"
	post("writing", attach, 204, false)
	remove := change("REMOVE")
	if len(remove["skillIds"].([]any)) != 2 {
		t.Fatal("incorrect evidence")
	}
	db.Exec(`UPDATE "Application" SET "profileId"='profile-1' WHERE id='app-other'`)
	_, err := db.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{ApplicationID: "app-other", ProfileID: "profile-1", To: domain.StatusSent, ExpectedUpdatedAt: db.Now.Add(-24 * time.Hour), Now: db.Now})
	if err != nil {
		t.Fatal(err)
	}
	frozen := func() string {
		var s string
		if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) FROM "Application" WHERE id='app-other'`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	sent := frozen()
	db.Exec(`DELETE FROM "ExperienceSkill" WHERE "experienceId"='existing' AND "skillId"='design'`)
	post("remove", remove, 409, false)
	db.Exec(`INSERT INTO "ExperienceSkill" ("experienceId","skillId") VALUES ('existing','design')`)
	entry := remove["entry"].(map[string]any)
	entry["role"] = "tampered"
	post("remove", remove, 409, false)
	entry["role"] = "Original"
	post("remove", remove, 204, false)
	post("remove", remove, 204, true)
	if e.request(t, "GET", path+"&id=existing", nil, h).Code != 404 {
		t.Fatal("role remains")
	}
	db.Exec(`DELETE FROM "Skill" WHERE id='design'`)
	remove["action"] = "RESTORE"
	other := bearer(e.issueToken(t, false))
	other["Idempotency-Key"] = h["Idempotency-Key"]
	if e.request(t, "POST", path, remove, other).Code != 409 || e.request(t, "POST", endpoint+"profile-2", remove, h).Code != 409 {
		t.Fatal("undo not bound to token and profile")
	}
	entry["role"] = "tampered"
	post("remove", remove, 409, false)
	entry["role"] = "Original"
	post("remove", remove, 204, false)
	post("remove", remove, 204, true)
	checkSort("existing", 7)
	restored := read("existing")
	if len(restored["skillIds"].([]any)) != 1 || restored["skillIds"].([]any)[0] == "design" || restored["entry"].(map[string]any)["revision"] == entry["revision"] || !strings.Contains(sent, "Original") || sent != frozen() {
		t.Fatal("invalid restored role or snapshot")
	}
}

func TestExperienceManagementSkillLimit(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.ProfileExperience = true
	e.server.config.ExperienceManage = true
	e.server.config.ProfileSkills = true
	h := bearer(e.issueToken(t, false))
	const path = "/api/mobile/v1/profile/experience/manage?profileId=profile-1"
	e.database.Exec(`INSERT INTO "Experience" (id,"profileId",role,"updatedAt") VALUES ('large','profile-1','Studio',CURRENT_TIMESTAMP)`)
	for batch := 0; batch < 10; batch++ {
		var values []string
		var args []any
		for i := 0; i < 100; i++ {
			id := "design-" + strconv.Itoa(batch*100+i)
			values = append(values, `(?,'profile-1',?,'',?,CURRENT_TIMESTAMP)`)
			args = append(args, id, id, batch*100+i)
		}
		e.database.Exec(`INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt") VALUES `+strings.Join(values, ","), args...)
	}
	e.database.Exec(`INSERT INTO "ExperienceSkill" ("experienceId","skillId") SELECT 'large',id FROM "Skill" WHERE "profileId"='profile-1'`)
	read := func() domain.ExperienceDetails {
		t.Helper()
		r := e.request(t, "GET", path+"&id=large", nil, h)
		if r.Code != 200 {
			t.Fatalf("details: %d %s", r.Code, r.Body.String())
		}
		return decodeBody[domain.ExperienceDetails](t, r)
	}
	before := read()
	if len(before.SkillIDs) != 1000 || len(before.Skills) != 1000 {
		t.Fatal("truncated skills")
	}
	h["Idempotency-Key"] = "experience-limit-attach"
	add := map[string]any{"action": "ATTACH", "id": "large", "revision": before.Entry.Revision, "skillIds": before.SkillIDs, "name": "Extra"}
	if e.request(t, "POST", path, add, h).Code != 409 {
		t.Fatal("skill limit not enforced")
	}
	h["Idempotency-Key"] = "experience-limit-undo"
	for _, action := range []string{"REMOVE", "RESTORE"} {
		body := map[string]any{"action": action, "entry": before.Entry, "skillIds": before.SkillIDs}
		if r := e.request(t, "POST", path, body, h); r.Code != 204 {
			t.Fatalf("%s: %d %s", action, r.Code, r.Body.String())
		}
	}
	if len(read().SkillIDs) != 1000 {
		t.Fatal("incomplete restoration")
	}
}
