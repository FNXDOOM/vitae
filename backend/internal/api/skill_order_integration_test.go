//go:build integration

package api

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestProfileSkillOrderLimit(t *testing.T) {
	e := newTestAPI(t)
	headers := bearer(e.pairDevice(t))
	e.server.config.ProfileSkills = true
	const url = "/api/mobile/v1/profile/skills/order?profileId=profile-1"
	const insert = `INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt") VALUES `
	var positions []int
	for batch := 0; batch < 10; batch++ {
		var values []string
		var args []any
		for i := batch * 100; i < (batch+1)*100; i++ {
			name := "skill-" + strconv.Itoa(i)
			values = append(values, `(?,'profile-1',?,'',?,CURRENT_TIMESTAMP)`)
			args = append(args, name, name, i)
			positions = append(positions, 999-i)
		}
		e.database.Exec(insert+strings.Join(values, ","), args...)
	}
	read := func() domain.SkillOrder {
		t.Helper()
		response := e.request(t, "GET", url, nil, headers)
		if response.Code != 200 {
			t.Fatalf("read: %d", response.Code)
		}
		return decodeBody[domain.SkillOrder](t, response)
	}
	first := read()
	headers["Idempotency-Key"] = "maximum-order-test"
	r := e.request(t, "POST", url, map[string]any{"revision": first.Revision, "order": "manual", "positions": positions}, headers)
	if r.Code != 204 {
		t.Fatalf("maximum reorder: %d %s", r.Code, r.Body.String())
	}
	next := read()
	if len(next.Items) != 1000 || next.Order != "manual" {
		t.Fatal("incomplete list")
	}
	for i, item := range next.Items {
		if item != first.Items[999-i] {
			t.Fatalf("wrong skill at %d", i)
		}
	}
	e.database.Exec(insert + `('extra','profile-1','extra','',1000,CURRENT_TIMESTAMP)`)
	if e.request(t, "GET", url, nil, headers).Code != 409 {
		t.Fatal("oversized list was truncated")
	}
}

func TestProfileSkillOrder(t *testing.T) {
	e := newTestAPI(t)
	headers := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/profile/skills/order?profileId="
	const url = path + "profile-1"
	if e.request(t, "GET", url, nil, headers).Code != 404 {
		t.Fatal("order must default off")
	}
	e.server.config.ProfileSkills = true
	db := e.database
	db.Exec(`UPDATE "Profile" SET settings=`+db.JSONPlaceholder()+` WHERE id='profile-1'`, `{"baseThemeId":"paper","custom":{"retained":true}}`)
	db.Exec(`INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt") VALUES
		('a','profile-1','Sketch','Tools',0,CURRENT_TIMESTAMP),
		('b','profile-1','Figma','Tools',1,CURRENT_TIMESTAMP),
		('c','profile-1','Pen','Art',2,CURRENT_TIMESTAMP),
		('d','profile-2','Sketch','Other',8,CURRENT_TIMESTAMP)`)
	db.Exec(`INSERT INTO "Project" (id,"profileId",name,"updatedAt") VALUES ('project','profile-1','Portfolio',CURRENT_TIMESTAMP)`)
	db.Exec(`INSERT INTO "ProjectSkill" ("projectId","skillId") VALUES ('project','c')`)
	db.Exec(`UPDATE "Application" SET "profileId"='profile-1' WHERE id='app-other'`)
	_, err := db.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID: "app-other", ProfileID: "profile-1", To: domain.StatusSent, ExpectedUpdatedAt: db.Now.Add(-24 * time.Hour), Now: db.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	text := func(query string) string {
		t.Helper()
		var value string
		if err := db.DB.QueryRow(query).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	const frozen = `SELECT CAST(frozen AS TEXT) FROM "Application" WHERE id='app-other'`
	sent := text(frozen)
	type view struct {
		Revision, Order string
		Items           []domain.ProfileSkill
	}
	read := func(profile string) view {
		t.Helper()
		r := e.request(t, "GET", path+profile, nil, headers)
		if r.Code != 200 {
			t.Fatalf("read %d %s", r.Code, r.Body.String())
		}
		return decodeBody[view](t, r)
	}
	first := read("profile-1")
	if first.Order != "relevance" || len(first.Items) != 3 || len(first.Revision) != 64 {
		t.Fatal("wrong initial order")
	}
	body := map[string]any{"revision": first.Revision, "order": "manual"}
	post := func(key string, want int, replay bool) {
		t.Helper()
		headers["Idempotency-Key"] = "profile-order-test-" + key
		r := e.request(t, "POST", url, body, headers)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("%s: %d %s", key, r.Code, r.Body.String())
		}
	}
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	read("profile-1")
	post("reader", 403, false)
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	for _, bad := range []any{nil, []int{}, []int{0, 1}, []int{1, 1, 2}, []int{-1, 0, 1}, []int{3, 0, 1}, []any{nil, 1, 2}} {
		body["positions"] = bad
		post("invalid", 400, false)
	}
	body["positions"] = []int{2, 0, 1}
	body["order"] = "relevance"
	post("mixed", 400, false)
	body["order"] = "manual"
	body["revision"] = read("profile-2").Revision
	post("scope", 409, false)
	body["revision"] = first.Revision
	post("move", 204, false)
	post("move", 204, true)
	second := read("profile-1")
	if second.Order != "manual" || second.Items[0] != first.Items[2] || second.Items[1] != first.Items[0] || second.Items[2] != first.Items[1] {
		t.Fatal("incorrect manual order")
	}
	delete(body, "positions")
	body["order"] = "relevance"
	post("move", 409, false)
	post("stale", 409, false)
	body["revision"] = second.Revision
	post("reset", 204, false)
	third := read("profile-1")
	if third.Order != "relevance" || third.Revision == second.Revision || third.Items[0] != first.Items[2] {
		t.Fatal("preference reset changed order or did not invalidate revision")
	}
	body["order"] = "manual"
	post("stale-mode", 409, false)
	body["revision"] = third.Revision
	db.Exec(`UPDATE "Skill" SET "group"='Edited' WHERE id='b'`)
	post("stale-list", 409, false)
	settings := text(`SELECT CAST(settings AS TEXT) FROM "Profile" WHERE id='profile-1'`)
	if !strings.Contains(settings, "paper") || !strings.Contains(settings, "retained") || text(frozen) != sent ||
		text(`SELECT "skillId" FROM "ProjectSkill" WHERE "projectId"='project'`) != "c" ||
		text(`SELECT CAST(sort AS TEXT) FROM "Skill" WHERE id='d'`) != "8" || read("profile-2").Order != "relevance" {
		t.Fatal("order changed unrelated data")
	}
}
