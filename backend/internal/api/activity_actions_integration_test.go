//go:build integration

package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestActivityNoteUndoAndPrep(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.Activity = true
	h := bearer(e.issueToken(t, false))
	reader := bearer(e.issueToken(t, true))
	const path = "/api/mobile/v1/applications/app-sent/activity?profileId=profile-1"
	const stamp = "2026-01-02T00:00:00Z"
	const created = "2026-01-01T00:00:00Z"
	e.database.Exec(`INSERT INTO "Note" (id,"applicationId",body,"createdAt","updatedAt") VALUES ('n','app-sent','Original',?,?)`, created, stamp)
	e.database.Exec(`INSERT INTO "Interview" (id,"applicationId",round,prep,"updatedAt") VALUES ('r','app-sent',1,`+e.database.JSONPlaceholder()+`,?)`,
		`[{"text":"Read","why":"Prepare","extra":"keep"},{"text":"Ask","done":true}]`, stamp)
	read := func() map[string]any {
		t.Helper()
		res := e.request(t, "GET", path, nil, reader)
		if res.Code != 200 {
			t.Fatalf("read: %s", res.Body.String())
		}
		return decodeBody[map[string]any](t, res)
	}
	round := func() map[string]any { return read()["rounds"].([]any)[0].(map[string]any) }
	if round()["prep"] != nil {
		t.Fatal("unexpected prep while disabled")
	}
	rev := read()["revision"]
	body := map[string]any{"kind": "DELETE_NOTE", "revision": rev, "id": "n", "itemRevision": stamp, "created": created, "text": "Original"}
	post := func(key string, status int, replay bool) {
		t.Helper()
		h["Idempotency-Key"] = "activity-test-key-" + key
		res := e.request(t, "POST", path, body, h)
		if res.Code != status || (res.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("%s: want %d replay=%t got %d %s", key, status, replay, res.Code, res.Body.String())
		}
	}
	post("remove", 404, false)
	e.server.config.NoteUndo = true
	reader["Idempotency-Key"] = "activity-test-key-remove"
	if e.request(t, "POST", path, body, reader).Code != 403 {
		t.Fatal("read-only delete")
	}
	if e.request(t, "POST", strings.Replace(path, "profile-1", "profile-2", 1), body, h).Code != 404 {
		t.Fatal("wrong profile delete")
	}
	body["text"] = "Changed"
	post("remove", 409, false)
	body["text"] = "Original"
	body["itemRevision"] = created
	post("remove", 409, false)
	body["itemRevision"] = stamp
	post("remove", 204, false)
	post("remove", 204, true)
	if len(read()["notes"].([]any)) != 0 {
		t.Fatal("note remains")
	}
	body["kind"] = "RESTORE_NOTE"
	other := bearer(e.issueToken(t, false))
	other["Idempotency-Key"] = h["Idempotency-Key"]
	if e.request(t, "POST", path, body, other).Code != 409 {
		t.Fatal("another device restored the note")
	}
	post("unrelated", 409, false)
	body["text"] = "Altered"
	post("remove", 409, false)
	body["text"] = "Original"
	post("remove", 204, false)
	post("remove", 204, true)
	notes := read()["notes"].([]any)
	if len(notes) != 1 {
		t.Fatal("restore duplicated or missing")
	}
	n := notes[0].(map[string]any)
	if n["text"] != "Original" || n["created"] != created || n["revision"] != stamp || n["id"] == "n" {
		t.Fatal("wrong restored note", n)
	}

	body = map[string]any{"kind": "TICK_PREP", "revision": rev, "id": "r", "itemRevision": stamp, "index": 0, "done": true}
	post("tick", 404, false)
	e.server.config.InterviewPrep = true
	if e.request(t, "POST", path, body, reader).Code != 403 {
		t.Fatal("read-only checklist change")
	}
	delete(body, "done")
	post("tick", 400, false)
	body["done"] = true
	body["index"] = 2
	post("tick", 409, false)
	body["index"] = 0
	post("tick", 204, false)
	post("tick", 204, true)
	post("stale", 409, false)
	r := round()
	items := r["prep"].([]any)
	first := items[0].(map[string]any)
	if first["done"] != true || first["doneAt"] == nil || first["extra"] != nil || first["why"] != "Prepare" || items[1].(map[string]any)["done"] != true {
		t.Fatal("invalid projected checklist", items)
	}
	body["itemRevision"] = r["revision"]
	body["done"] = false
	post("untick", 204, false)
	first = round()["prep"].([]any)[0].(map[string]any)
	if first["done"] != false || first["doneAt"] != nil || read()["revision"] != rev {
		t.Fatal("undo or application clock")
	}
	var raw string
	if err := e.database.DB.QueryRow(`SELECT prep FROM "Interview" WHERE id='r'`).Scan(&raw); err != nil || !strings.Contains(raw, "keep") {
		t.Fatal("lost unrelated data", err)
	}
	body["itemRevision"] = round()["revision"]
	e.database.Exec(`UPDATE "Interview" SET prep=`+e.database.JSONPlaceholder()+` WHERE id='r'`, `[{"text":42}]`)
	if round()["prep"] != nil {
		t.Fatal("invalid checklist exposed")
	}
	post("bad-list", 409, false)
}

func TestProfileExperience(t *testing.T) {
	e := newTestAPI(t)
	h := bearer(e.issueToken(t, false))
	reader := bearer(e.issueToken(t, true))
	const path = "/api/mobile/v1/profile/experience?profileId=profile-1"
	const stamp = "2026-01-01T12:00:00Z"
	if e.request(t, "GET", path, nil, h).Code != 404 {
		t.Fatal("enabled by default")
	}
	e.server.config.ProfileExperience = true
	for i := 0; i < 27; i++ {
		profile := "profile-1"
		if i == 26 {
			profile = "profile-2"
		}
		e.database.Exec(`INSERT INTO "Experience" (id,"profileId",role,sort,volunteering,"updatedAt") VALUES (?,?,'Original',7,true,?)`, fmt.Sprintf("role-%02d", i), profile, stamp)
	}
	page := func(query string) map[string]any {
		t.Helper()
		res := e.request(t, "GET", path+query, nil, reader)
		if res.Code != 200 {
			t.Fatalf("list %d %s", res.Code, res.Body.String())
		}
		return decodeBody[map[string]any](t, res)
	}
	first := page("")
	last := page("&after=role-24")
	if first["nextCursor"] != "role-24" || len(first["items"].([]any)) != 25 || last["nextCursor"] != nil || len(last["items"].([]any)) != 1 {
		t.Fatal("page boundaries or profile scope")
	}
	row := first["items"].([]any)[0].(map[string]any)
	if row["volunteering"] != true || row["id"] != "role-00" {
		t.Fatal("wrong role")
	}
	post := func(key string, status int, replay bool) {
		t.Helper()
		h["Idempotency-Key"] = "profile-experience-" + key
		res := e.request(t, "POST", path, row, h)
		if res.Code != status || (res.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("%s: want %d replay=%t got %d %s", key, status, replay, res.Code, res.Body.String())
		}
	}
	post("edit", 400, false)
	delete(row, "volunteering")
	delete(row, "startYear")
	post("edit", 400, false)
	row["startYear"] = 2022
	row["startMonth"] = 13
	post("edit", 400, false)
	row["startMonth"] = 3
	row["role"] = strings.Repeat("😀", 101)
	post("edit", 400, false)
	row["role"] = "New role"
	row["bullets"] = "First\nSecond"
	row["current"] = true
	row["id"] = "role-26"
	post("scope", 409, false)
	row["id"] = "role-00"
	db := e.database
	db.Exec(`INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt") VALUES ('linked','profile-1','Editing','Writing',0,?)`, stamp)
	db.Exec(`INSERT INTO "ExperienceSkill" ("experienceId","skillId") VALUES ('role-00','linked')`)
	db.Exec(`UPDATE "Application" SET "profileId"='profile-1' WHERE id='app-other'`)
	_, err := db.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID: "app-other", ProfileID: "profile-1", To: domain.StatusSent, ExpectedUpdatedAt: db.Now.Add(-24 * time.Hour), Now: db.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	frozen := func() string {
		var value string
		if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) FROM "Application" WHERE id='app-other'`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	sent := frozen()
	reader["Idempotency-Key"] = "profile-experience-edit"
	if e.request(t, "POST", path, row, reader).Code != 403 {
		t.Fatal("read-only write")
	}
	post("edit", 204, false)
	post("edit", 204, true)
	post("stale", 409, false)
	row["company"] = "Changed"
	post("edit", 409, false)
	updated := page("")["items"].([]any)[0].(map[string]any)
	if updated["role"] != "New role" || updated["bullets"] != "First\nSecond" || updated["startYear"] != float64(2022) || updated["volunteering"] != true || updated["current"] != true || updated["revision"] == stamp {
		t.Fatal("incomplete edit", updated)
	}
	var count int
	if !strings.Contains(sent, "Original") || frozen() != sent {
		t.Fatal("experience edit changed the sent snapshot")
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "ExperienceSkill" s JOIN "Experience" e ON e.id=s."experienceId"
		WHERE e.id='role-00' AND e.sort=7 AND s."skillId"='linked'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("experience edit changed ordering or skill evidence", err)
	}
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "Experience" WHERE sort=7 AND role='Original'`).Scan(&count); err != nil || count != 26 {
		t.Fatal("unexpected change to other roles", err)
	}
}
