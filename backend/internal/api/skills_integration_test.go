//go:build integration

package api

import (
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestProfileSkills(t *testing.T) {
	e := newTestAPI(t)
	headers := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/profile/skills?profileId="
	const url = path + "profile-1"
	if e.request(t, "GET", url, nil, headers).Code != 404 {
		t.Fatal("skills must default off")
	}
	e.server.config.ProfileSkills = true
	read := func(id string) domain.ProfileSkills {
		response := e.request(t, "GET", path+id, nil, headers)
		if response.Code != 200 {
			t.Fatalf("read: %d %s", response.Code, response.Body.String())
		}
		return decodeBody[domain.ProfileSkills](t, response)
	}
	first := read("profile-1")
	edit := map[string]any{"action": "ADD", "name": "Figma", "group": "Design", "revision": first.Revision}
	post := func(key string, want int, replay bool) {
		headers["Idempotency-Key"] = "profile-skill-test-" + key
		response := e.request(t, "POST", url, edit, headers)
		if response.Code != want || (response.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("%s: %d %s", key, response.Code, response.Body.String())
		}
	}
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	read("profile-1")
	post("add", 403, false)
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	edit["name"] = strings.Repeat("😀", 51)
	post("long", 400, false)
	edit["name"] = "Figma"
	post("add", 204, false)
	post("add", 204, true)
	const stamp = "2026-01-01T00:00:00Z"
	e.database.Exec(`INSERT INTO "Experience" (id,"profileId",role,company,bullets,sort,"updatedAt") VALUES ('linked-role','profile-1','Designer','Studio','',0,?)`, stamp)
	e.database.Exec(`INSERT INTO "Project" (id,"profileId",name,"updatedAt") VALUES ('linked-project','profile-1','Portfolio',?)`, stamp)
	e.database.Exec(`INSERT INTO "ExperienceSkill" ("experienceId","skillId") SELECT 'linked-role',id FROM "Skill" WHERE "profileId"='profile-1'`)
	e.database.Exec(`INSERT INTO "ProjectSkill" ("projectId","skillId") SELECT 'linked-project',id FROM "Skill" WHERE "profileId"='profile-1'`)
	checkLinks := func(want int) {
		t.Helper()
		var roles, projects, parents int
		err := e.database.DB.QueryRow(`SELECT
			(SELECT COUNT(*) FROM "ExperienceSkill" WHERE "experienceId"='linked-role'),
			(SELECT COUNT(*) FROM "ProjectSkill" WHERE "projectId"='linked-project'),
			(SELECT COUNT(*) FROM "Experience" WHERE id='linked-role') + (SELECT COUNT(*) FROM "Project" WHERE id='linked-project')`).Scan(&roles, &projects, &parents)
		if err != nil || roles != want || projects != want || parents != 2 {
			t.Fatalf("role links %d, project links %d, parents %d: %v", roles, projects, parents, err)
		}
	}
	edit["revision"], edit["name"], edit["group"] = read("profile-1").Revision, "FIGMA", "Layout"
	post("regroup", 204, false)
	post("regroup", 204, true)
	if items := read("profile-1").Items; len(items) != 1 || items[0].Name != "Figma" || items[0].Group != "Layout" {
		t.Fatal("duplicate did not preserve spelling and move group")
	}
	edit["name"] = "Figma"
	edit["action"] = "GROUP"
	post("add", 409, false)
	post("move", 409, false)
	edit["revision"] = read("profile-2").Revision
	post("move", 409, false)
	edit["revision"] = read("profile-1").Revision
	edit["group"] = "bad:group"
	post("move", 400, false)
	edit["group"] = "Tools"
	post("move", 204, false)
	moved := read("profile-1")
	if len(moved.Items) != 1 || moved.Items[0].Group != "Tools" || len(read("profile-2").Items) != 0 {
		t.Fatal("unexpected skill ownership")
	}
	checkLinks(1)
	edit = map[string]any{"revision": moved.Revision, "action": "RENAME_GROUP", "fromGroup": "Tools", "group": "Studio"}
	post("rename", 204, false)
	post("rename", 204, true)
	checkLinks(1)
	edit = map[string]any{"revision": read("profile-1").Revision, "name": "Figma", "action": "REMOVE"}
	post("remove", 204, false)
	post("remove", 204, true)
	checkLinks(0)
	if len(read("profile-1").Items) != 0 {
		t.Fatal("skill retained")
	}
	revision := read("profile-1").Revision
	results := make(chan int, 2)
	for _, name := range []string{"Sketch", "Inkscape"} {
		h := map[string]string{"Authorization": headers["Authorization"], "Idempotency-Key": "concurrent-skill-" + name}
		go func() {
			results <- e.request(t, "POST", url, map[string]any{"revision": revision, "action": "ADD", "name": name, "group": ""}, h).Code
		}()
	}
	a, b := <-results, <-results
	if !((a == 204 && b == 409) || (b == 204 && a == 409)) || len(read("profile-1").Items) != 1 {
		t.Fatalf("competing edits: %d %d", a, b)
	}
}

func TestProfileSkillGroupRename(t *testing.T) {
	e := newTestAPI(t)
	headers := bearer(e.pairDevice(t))
	const url = "/api/mobile/v1/profile/skills?profileId=profile-1"
	e.database.Exec(`INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt") VALUES
		('a','profile-1','Figma','Tools',1,CURRENT_TIMESTAMP),
		('b','profile-1','Sketch','Design',2,CURRENT_TIMESTAMP),
		('c','profile-1','Pen','Tools',3,CURRENT_TIMESTAMP),
		('d','profile-1','Ink','tools',4,CURRENT_TIMESTAMP),
		('e','profile-2','Pen','Tools',1,CURRENT_TIMESTAMP)`)
	e.database.Exec(`UPDATE "Application" SET "profileId"='profile-1' WHERE id='app-other'`)
	_, err := e.database.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID: "app-other", ProfileID: "profile-1", To: domain.StatusSent,
		ExpectedUpdatedAt: e.database.Now.Add(-24 * time.Hour), Now: e.database.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		t.Helper()
		var frozen string
		if err := e.database.DB.QueryRow(`SELECT CAST(frozen AS TEXT) FROM "Application" WHERE id='app-other'`).Scan(&frozen); err != nil {
			t.Fatal(err)
		}
		return frozen
	}
	sent := snapshot()
	if !strings.Contains(sent, `"Tools"`) {
		t.Fatal("sent snapshot missing original group")
	}
	e.server.config.ProfileSkills = true
	read := func() domain.ProfileSkills {
		return decodeBody[domain.ProfileSkills](t, e.request(t, "GET", url, nil, headers))
	}
	before := read()
	body := map[string]any{"action": "RENAME_GROUP", "fromGroup": "Tools", "group": "Design", "revision": before.Revision}
	post := func(key string, want int) {
		t.Helper()
		headers["Idempotency-Key"] = "rename-skill-group-" + key
		if got := e.request(t, "POST", url, body, headers); got.Code != want {
			t.Fatalf("%s: %d want %d: %s", key, got.Code, want, got.Body.String())
		}
	}
	e.server.config.ProfileSkills = false
	post("disabled", 404)
	e.server.config.ProfileSkills = true
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	post("readonly", 403)
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	for _, field := range []string{"fromGroup", "group"} {
		value := body[field]
		for _, invalid := range []string{" ", "foo:bar", "bad·group", strings.Repeat("😀", 31)} {
			body[field] = invalid
			post("invalid", 400)
		}
		delete(body, field)
		post("missing", 400)
		body[field] = value
	}
	body["name"] = ""
	post("mixed", 400)
	delete(body, "name")
	body["fromGroup"] = "Absent"
	post("missing-source", 409)
	body["fromGroup"] = " Tools "
	body["group"] = " Design "
	post("merge", 204)
	post("stale", 409)
	body["group"] = "Other"
	post("merge", 409)
	after := read()
	if snapshot() != sent {
		t.Fatal("group merge rewrote a sent snapshot")
	}
	if len(after.Items) != 4 || after.Revision == before.Revision {
		t.Fatal("unexpected group merge")
	}
	for i, item := range after.Items {
		want := before.Items[i]
		if want.Group == "Tools" {
			want.Group = "Design"
		}
		if item != want {
			t.Fatalf("skill %d: %+v want %+v", i, item, want)
		}
	}
	var other string
	if err := e.database.DB.QueryRow(`SELECT "group" FROM "Skill" WHERE id='e'`).Scan(&other); err != nil || other != "Tools" {
		t.Fatalf("other profile changed: %q %v", other, err)
	}
}
