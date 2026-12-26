//go:build integration

package api

import (
	"encoding/json"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestProfileCopy(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.ProfileManagement = true
	db := e.database
	token := e.issueToken(t, false)
	const path = "/api/mobile/v1/profiles/manage?profileId=profile-1"
	read := func() domain.ProfileManagement {
		t.Helper()
		r := e.request(t, "GET", path, nil, bearer(token))
		if r.Code != 200 {
			t.Fatalf("management read %d: %s", r.Code, r.Body)
		}
		return decodeBody[domain.ProfileManagement](t, r)
	}
	copyProfile := func(revision string, status int, replay bool) string {
		t.Helper()
		h := bearer(token)
		h["Idempotency-Key"] = "copy-profile-fixture"
		r := e.request(t, "POST", path, map[string]string{"revision": revision, "action": "COPY", "name": "  New copy "}, h)
		if r.Code != status || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("copy %d: %s", r.Code, r.Body)
		}
		if status != 200 {
			return ""
		}
		return decodeBody[map[string]string](t, r)["profileId"]
	}
	count := func(query string, want int) {
		t.Helper()
		var n int
		if err := db.DB.QueryRow(query).Scan(&n); err != nil || n != want {
			t.Fatalf("%s: %d want %d, %v", query, n, want, err)
		}
	}
	db.Exec(`UPDATE "Profile" SET headline='Editor',summary='Summary',"levelFrom"='mid',"levelTo"='lead',"workplaceSeenAt"=CURRENT_TIMESTAMP,settings=`+db.JSONPlaceholder()+` WHERE id='profile-1'`, `{"other":"retained","resumeSections":"bad"}`)
	db.Exec(`INSERT INTO "Skill" (id,"profileId",name,"group",sort) VALUES ('skill','profile-1','Go','Code',7)`)
	for _, table := range []string{"Experience", "Project", "Education", "Certification", "Publication", "Reference"} {
		db.Exec(`INSERT INTO "` + table + `" (id,"profileId",sort,"updatedAt") VALUES ('source','profile-1',8,CURRENT_TIMESTAMP)`)
	}
	db.Exec(`UPDATE "Experience" SET role='Engineer',volunteering=true WHERE id='source'`)
	db.Exec(`UPDATE "Reference" SET email='private@example.org' WHERE id='source'`)
	db.Exec(`INSERT INTO "ExperienceSkill" ("experienceId","skillId") VALUES ('source','skill')`)
	db.Exec(`INSERT INTO "CustomSection" (id,"profileId",title,"updatedAt") VALUES ('awards','profile-1','Awards',CURRENT_TIMESTAMP)`)
	db.Exec(`INSERT INTO "CustomItem" (id,"sectionId",title,"onResumes","updatedAt") VALUES ('item','awards','Prize',false,CURRENT_TIMESTAMP)`)
	// Invalid layout discovered after inserting the owned rows must roll
	// back the entire copy and leave this key usable.
	copyProfile(read().Revision, 409, false)
	count(`SELECT COUNT(*) FROM "Profile" WHERE name='New copy'`, 0)
	count(`SELECT COUNT(*) FROM "CustomItem" WHERE title='Prize'`, 1)
	db.Exec(`UPDATE "Profile" SET settings=`+db.JSONPlaceholder()+` WHERE id='profile-1'`, `{"other":"retained","resumeSections":"{\"order\":[\"skills\",\"custom:awards\"],\"off\":[\"custom:awards\"],\"titles\":{\"custom:awards\":\"Awards\"},\"entrySkills\":false}"}`)
	previous := read()
	db.Exec(`INSERT INTO "ProjectSkill" ("projectId","skillId") VALUES ('source','skill')`)
	copyProfile(previous.Revision, 409, false)
	current := read()
	id := copyProfile(current.Revision, 200, false)
	if id == "" || id == "profile-1" || copyProfile(current.Revision, 200, true) != id {
		t.Fatal("unstable copy ID")
	}
	assertSelection(t, e, id)
	count(`SELECT COUNT(*) FROM "Profile" WHERE name='New copy' AND headline='Editor' AND summary='Summary' AND "levelFrom"='mid' AND "levelTo"='lead' AND "workplaceSeenAt" IS NOT NULL AND sort=2`, 1)
	for _, table := range []string{"Experience", "Project", "Education", "Certification", "Publication", "Reference"} {
		count(`SELECT COUNT(*) FROM "`+table+`" a JOIN "`+table+`" b ON a."createdAt"=b."createdAt" JOIN "Profile" p ON p.id=b."profileId" WHERE a.id='source' AND b.id<>a.id AND b.sort=8 AND p.name='New copy'`, 1)
	}
	count(`SELECT COUNT(*) FROM "Reference" WHERE email='private@example.org'`, 2)
	count(`SELECT COUNT(*) FROM "Experience" WHERE role='Engineer' AND volunteering=true`, 2)
	for _, link := range []struct{ table, key string }{{"Experience", "experienceId"}, {"Project", "projectId"}} {
		count(`SELECT COUNT(*) FROM "`+link.table+`Skill" l JOIN "Skill" s ON s.id=l."skillId" JOIN "`+link.table+`" e ON e.id=l."`+link.key+`" WHERE e.id<>'source' AND s.id<>'skill' AND s."profileId"=e."profileId" AND s."group"='Code' AND s.sort=7`, 1)
	}
	var settings, section string
	if err := db.DB.QueryRow(`SELECT CAST(p.settings AS TEXT),s.id FROM "Profile" p JOIN "CustomSection" s ON s."profileId"=p.id JOIN "CustomItem" i ON i."sectionId"=s.id WHERE p.name='New copy' AND i.id<>'item' AND i.title='Prize' AND i."onResumes"=false`).Scan(&settings, &section); err != nil {
		t.Fatal(err)
	}
	var prefs map[string]string
	var layout struct {
		Order, Off  []string
		Titles      map[string]string
		EntrySkills *bool
	}
	if json.Unmarshal([]byte(settings), &prefs) != nil || prefs["other"] != "retained" || json.Unmarshal([]byte(prefs["resumeSections"]), &layout) != nil ||
		len(layout.Order) != 2 || layout.Order[1] != "custom:"+section || len(layout.Off) != 1 || layout.Off[0] != layout.Order[1] || layout.Titles[layout.Off[0]] != "Awards" || layout.EntrySkills == nil || *layout.EntrySkills {
		t.Fatal("layout did not follow new section IDs")
	}
	count(`SELECT COUNT(*) FROM "Application" a JOIN "Profile" p ON a."profileId"=p.id WHERE p.name='New copy'`, 0)
	db.Exec(`INSERT INTO "Skill" (id,"profileId",name) VALUES ('foreign','profile-2','SQL')`)
	db.Exec(`INSERT INTO "ProjectSkill" ("projectId","skillId") VALUES ('source','foreign')`)
	if r := e.request(t, "GET", path, nil, bearer(token)); r.Code != 409 {
		t.Fatalf("cross-profile link accepted: %d", r.Code)
	}
}

func TestConcurrentProfileRemoval(t *testing.T) {
	e := newTestAPI(t)
	e.database.Exec(`DELETE FROM "Profile" WHERE id='first'`)
	e.server.config.ProfileManagement = true
	e.server.config.ProfileDeletion = true
	token := e.issueToken(t, false)
	const path = "/api/mobile/v1/profiles/manage?profileId="
	start := make(chan struct{})
	results := make(chan int, 2)
	for _, id := range []string{"profile-1", "profile-2"} {
		view := decodeBody[domain.ProfileManagement](t, e.request(t, "GET", path+id, nil, bearer(token)))
		go func() {
			<-start
			h := bearer(token)
			h["Idempotency-Key"] = "delete-competing-" + id
			results <- e.request(t, "POST", path+id, map[string]any{"revision": view.Revision, "action": "DELETE", "confirm": true}, h).Code
		}()
	}
	close(start)
	a, b := <-results, <-results
	var n int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "Profile"`).Scan(&n); err != nil || n != 1 || !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("delete statuses %d %d, survivors %d, %v", a, b, n, err)
	}
}
