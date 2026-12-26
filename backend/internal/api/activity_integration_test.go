//go:build integration

package api

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestActivityHistory(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.Activity = true
	h := bearer(e.issueToken(t, true))
	const path = "/api/mobile/v1/applications/app-sent/activity?profileId=profile-1"
	for i := 0; i < 51; i++ {
		e.database.Exec(`INSERT INTO "Note" (id,"applicationId",body,"createdAt","updatedAt") VALUES (?,'app-sent','history',?,?)`, fmt.Sprintf("history-%02d", i), e.database.Now, e.database.Now)
	}
	first := decodeBody[map[string]any](t, e.request(t, "GET", path, nil, h))
	cursor, _ := first["historyAfter"].(string)
	if len(first["notes"].([]any)) != 50 || cursor == "" {
		t.Fatal("missing history continuation")
	}
	second := decodeBody[map[string]any](t, e.request(t, "GET", path+"&historyAfter="+cursor, nil, h))
	if rows := second["notes"].([]any); len(rows) != 1 || rows[0].(map[string]any)["id"] != "history-00" || second["historyAfter"] != nil || second["nextRound"] != nil {
		t.Fatal("wrong older page")
	}
	e.database.Exec(`DELETE FROM "Note" WHERE id='history-50'`)
	if r := e.request(t, "GET", path+"&historyAfter="+cursor, nil, h); r.Code != 409 {
		t.Fatalf("shifted history: %d", r.Code)
	}
}

func TestActivitySkill(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.Activity = true
	headers := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/applications/app-sent/activity?profileId=profile-1"
	e.database.Exec(`UPDATE "Application" SET "match"=?,"extracted"=? WHERE id='app-sent'`, `{"items":[{"requirement":"Design","result":"gap","skill":null,"note":null,"experienceIds":[],"addable":"Figma"},{"requirement":"Design","result":"gap","skill":null,"note":null,"experienceIds":[]},{"requirement":"Design","result":"gap","skill":null,"note":null,"experienceIds":[],"addable":null}]}`,
		`{"title":null,"company":null,"role":null,"location":null,"mode":null,"salary":null,"deadline":null,"language":null,"asksForReferences":false,"requirements":[{"text":"Design","kind":"skill","skill":"Other","language":null,"years":null},{"text":"Design","kind":"skill","skill":"Figma","language":null,"years":null},{"text":"Design","kind":"skill","skill":"Forbidden","language":null,"years":null}]}`)
	for _, p := range []string{"profile-1", "profile-2"} {
		e.database.Exec(`INSERT INTO "Experience" (id,"profileId",role,company,bullets,sort,"updatedAt") VALUES (?,?,'Designer','Studio','Earlier',0,?)`, "private-"+p, p, "2026-01-01T00:00:00Z")
	}
	read := func() map[string]any {
		res := e.request(t, "GET", path, nil, headers)
		if res.Code != 200 || strings.Contains(res.Body.String(), "private-") {
			t.Fatal(res.Body.String())
		}
		return decodeBody[map[string]any](t, res)
	}
	data := read()
	if data["skillRoles"] != nil || data["match"].([]any)[0].(map[string]any)["addable"] != nil {
		t.Fatal("disabled skill exposure")
	}
	d := map[string]any{"index": 0, "name": "Figma"}
	body := map[string]any{"revision": data["revision"], "kind": "ADD_SKILL", "text": "Design", "skill": d}
	post := func(key string, want int, replay bool) {
		headers["Idempotency-Key"] = "add-match-skill-key-" + key
		res := e.request(t, "POST", path, body, headers)
		if res.Code != want || (res.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("want %d got %d %s", want, res.Code, res.Body.String())
		}
	}
	post("one", 404, false)
	e.server.config.MatchSkills = true
	choices := read()["match"].([]any)
	if choices[1].(map[string]any)["addable"] != "Figma" || choices[2].(map[string]any)["addable"] != nil {
		t.Fatal("legacy suggestion or explicit null mismatch")
	}
	roles := read()["skillRoles"].([]any)
	if len(roles) != 1 {
		t.Fatal("wrong role scope")
	}
	handle := roles[0].(map[string]any)["handle"]
	d["name"] = "Invented"
	post("one", 409, false)
	d["name"] = "Figma"
	post("one", 204, false)
	post("one", 204, true)
	data = read()
	if data["match"].([]any)[0].(map[string]any)["result"] != "partial" {
		t.Fatal("expected partial")
	}
	d["index"] = 1
	post("two", 409, false)
	body["revision"] = data["revision"]
	d["evidence"] = "Built a design library"
	post("two", 400, false)
	d["role"] = handle
	e.database.Exec(`UPDATE "Experience" SET "updatedAt"=? WHERE id='private-profile-1'`, "2026-02-01T00:00:00Z")
	post("two", 409, false)
	d["role"] = read()["skillRoles"].([]any)[0].(map[string]any)["handle"]
	for i := 0; i < 100; i++ {
		e.database.Exec(`INSERT INTO "Experience" (id,"profileId",role,company,bullets,sort,"updatedAt") VALUES (?,'profile-1','Earlier role','Studio','',-1,?)`, fmt.Sprintf("other-role-%03d", i), "2026-01-01T00:00:00Z")
	}
	first := read()["skillRoles"].([]any)
	if len(first) != 100 {
		t.Fatal("role page size")
	}
	page := e.request(t, "GET", path+"&roleAfter="+first[99].(map[string]any)["handle"].(string), nil, headers)
	second := decodeBody[map[string]any](t, page)["skillRoles"].([]any)
	if len(second) != 1 || second[0].(map[string]any)["handle"] != d["role"] {
		t.Fatal("role missing from second page")
	}
	post("two", 204, false)
	post("two", 204, true)
	if read()["match"].([]any)[1].(map[string]any)["note"] != "At Studio" {
		t.Fatal("missing evidence")
	}
	var bullets string
	var count int
	if err := e.database.DB.QueryRow(`SELECT bullets,(SELECT COUNT(*) FROM "Skill" WHERE "profileId"='profile-1') FROM "Experience" WHERE id='private-profile-1'`).Scan(&bullets, &count); err != nil || bullets != "Earlier\nBuilt a design library" || count != 1 {
		t.Fatalf("skill replay %d %q %v", count, bullets, err)
	}
}

func TestActivityMatch(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.Activity = true
	headers := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/applications/app-sent/activity?profileId=profile-1"
	const match = `{"items":[{"requirement":"Design","result":"covered","skill":"private-skill","experienceIds":["private-role"],"note":"At Studio"},{"requirement":"Editing","result":"partial","skill":null,"experienceIds":[],"note":null},{"requirement":"日本語","result":"gap","skill":null,"experienceIds":[],"note":"private-gap-note","mustHave":true}]}`
	e.database.Exec(`UPDATE "Application" SET "match"=? WHERE id='app-sent'`, match)
	read := func() map[string]any {
		res := e.request(t, "GET", path, nil, headers)
		if res.Code != 200 || strings.Contains(res.Body.String(), "private-") {
			t.Fatal("unsafe match response")
		}
		return decodeBody[map[string]any](t, res)
	}
	data := read()
	if data["match"] == nil {
		t.Fatal("missing saved match")
	}
	items := data["match"].([]any)
	if len(items) != 3 || items[0].(map[string]any)["note"] != "At Studio" || items[2].(map[string]any)["mustHave"] != true {
		t.Fatal("wrong match projection")
	}
	body := map[string]any{"kind": "MARK_GAP", "revision": data["revision"]}
	post := func(key, text string, want int) {
		body["text"] = text
		headers["Idempotency-Key"] = "match-activity-key-" + key
		if res := e.request(t, "POST", path, body, headers); res.Code != want {
			t.Fatalf("%s: %d want %d %s", key, res.Code, want, res.Body.String())
		}
	}
	for _, text := range []string{"Design", "Editing", "Invented"} {
		post("mark", text, 409)
	}
	post("mark", "日本語", 204)
	post("mark", "日本語", 204)
	post("duplicate", "日本語", 409)
	gap := func() any { return read()["match"].([]any)[2].(map[string]any)["knownGapId"] }
	id := gap()
	if id == nil {
		t.Fatal("missing undo identity")
	}
	body["kind"], body["id"] = "FORGET_GAP", id
	post("mark", "日本語", 409)
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	post("undo", "日本語", 403)
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	e.database.Exec(`UPDATE "KnownGap" SET id='replacement' WHERE "applicationId"='app-sent'`)
	post("undo", "日本語", 409)
	body["id"] = "replacement"
	post("undo", "日本語", 204)
	post("undo", "日本語", 204)
	if gap() != nil {
		t.Fatal("gap not cleared")
	}
	e.database.Exec(`UPDATE "Application" SET "match"=? WHERE id='app-sent'`, `{"items":[{"result":"gap","requirement":"日本語"}]}`)
	if read()["match"] != nil {
		t.Fatal("invalid match visible")
	}
	delete(body, "id")
	body["kind"] = "MARK_GAP"
	post("obsolete", "日本語", 409)
}

func TestActivityOffer(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.Activity = true
	headers := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/applications/app-sent/activity?profileId=profile-1"
	read := func() map[string]any { return decodeBody[map[string]any](t, e.request(t, "GET", path, nil, headers)) }
	if read()["offer"] != nil {
		t.Fatal("exposed offer outside offer stage")
	}
	e.database.Exec(`UPDATE "Application" SET status='OFFER',salary='Posted' WHERE id='app-sent'`)
	data := read()
	if data["offer"] == nil {
		t.Fatal("offer missing")
	}
	terms := map[string]any{"salary": " €82,000 ", "office": "Remote", "holidays": "25 days", "startDate": "2028-02-29", "decideBy": "2027-02-29"}
	body := map[string]any{"kind": "OFFER", "revision": data["revision"], "offer": terms}
	post := func(key string, want int) {
		headers["Idempotency-Key"] = "offer-activity-key-" + key
		res := e.request(t, "POST", path, body, headers)
		if res.Code != want {
			t.Fatalf("offer %s: %d want %d %s", key, res.Code, want, res.Body.String())
		}
	}
	post("create", 400)
	terms["decideBy"] = "2027-01-01"
	post("create", 204)
	post("create", 204)
	post("duplicate", 409)
	offer := read()["offer"].(map[string]any)
	saved := offer["terms"].(map[string]any)
	if offer["postedSalary"] != "Posted" || saved["salary"] != "€82,000" || saved["startDate"] != "2028-02-29" || saved["decideBy"] != "2027-01-01" {
		t.Fatal("incorrect terms")
	}
	body["id"], body["itemRevision"] = offer["id"], offer["revision"]
	delete(terms, "office")
	post("edit", 400)
	terms["office"] = "Hybrid"
	terms["startDate"] = ""
	post("edit", 204)
	post("stale", 409)
	offer = read()["offer"].(map[string]any)
	if offer["terms"].(map[string]any)["startDate"] != "" {
		t.Fatal("start date not cleared")
	}
	e.database.Exec(`UPDATE "Application" SET status='ACCEPTED' WHERE id='app-sent'`)
	body["itemRevision"] = offer["revision"]
	post("stage", 409)
	if read()["offer"] != nil {
		t.Fatal("offer still visible")
	}
}

func TestActivityFirstRound(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.Activity = true
	h := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/applications/app-sent/activity?profileId=profile-1"
	read := func() map[string]any {
		res := e.request(t, "GET", path, nil, h)
		var data map[string]any
		if res.Code != 200 || json.Unmarshal(res.Body.Bytes(), &data) != nil {
			t.Fatalf("activity %d: %s", res.Code, res.Body.String())
		}
		return data
	}
	data := read()
	if data["nextRound"] != float64(1) {
		t.Fatalf("expected first round with empty history: %v", data["nextRound"])
	}
	body := map[string]any{"revision": data["revision"], "kind": "NEXT_ROUND", "text": "Initial call", "details": map[string]any{"place": "", "people": "", "minutes": 30}}
	post := func(key string, want int) {
		t.Helper()
		h["Idempotency-Key"] = "first-round-test-" + key
		if res := e.request(t, "POST", path, body, h); res.Code != want {
			t.Fatalf("first round: %d want %d %s", res.Code, want, res.Body.String())
		}
	}
	e.database.Exec(`UPDATE "Application" SET "interviewEventId"='pending:test' WHERE id='app-sent'`)
	if read()["nextRound"] != nil {
		t.Fatal("reserved calendar exposed creation")
	}
	post("reserved", 409)
	e.database.Exec(`UPDATE "Application" SET "interviewEventId"=NULL WHERE id='app-sent'`)
	post("create", 204)
	post("create", 204)
	post("stale", 409)
	result := read()
	rounds := result["rounds"].([]any)
	if len(rounds) != 1 || rounds[0].(map[string]any)["round"] != float64(1) || result["nextRound"] != nil {
		t.Fatal("incorrect first round or duplicate")
	}
}

func TestActivityJourney(t *testing.T) {
	env := newTestAPI(t)
	headers := bearer(env.pairDevice(t))
	const base = "/api/mobile/v1/applications/app-sent/activity"
	const path = base + "?profileId=profile-1"
	if env.request(t, "GET", path, nil, headers).Code != 404 {
		t.Fatal("private activity enabled by default")
	}
	env.server.config.Activity = true
	env.database.Exec(`INSERT INTO "Interview" (id,"applicationId",round,place,notes,"updatedAt") VALUES ('round-1','app-sent',1,'Studio','First conversation',?)`, "2026-01-02T00:00:00Z")
	env.database.Exec(`INSERT INTO "StatusEvent" (id,"applicationId","from","to","at") VALUES ('history-1','app-sent','DRAFT','SENT',?)`, "2026-01-01T00:00:00Z")
	read := func() map[string]any {
		res := env.request(t, "GET", path, nil, headers)
		if res.Code != 200 {
			t.Fatalf("activity: %d %s", res.Code, res.Body.String())
		}
		return decodeBody[map[string]any](t, res)
	}
	for q, want := range map[string]int{"": 400, "?profileId=profile-2": 404, "?profileId=profile-1&profileId=profile-2": 400} {
		if res := env.request(t, "GET", base+q, nil, headers); res.Code != want {
			t.Fatal(q, res.Code)
		}
	}
	data := read()
	if len(data["events"].([]any)) == 0 {
		t.Fatal("missing stage history")
	}
	body := map[string]any{"revision": data["revision"], "kind": "NOTE", "text": "Private memo"}
	headers["Idempotency-Key"] = "activity-creation-key"
	post := func(want int) {
		res := env.request(t, "POST", path, body, headers)
		if res.Code != want {
			t.Fatalf("activity POST: %d want %d %s", res.Code, want, res.Body.String())
		}
	}
	post(204)
	post(204)
	env.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	post(403)
	read()
	env.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	body["text"] = "Different"
	post(409)
	notes := read()["notes"].([]any)
	var memo map[string]any
	for _, v := range notes {
		n := v.(map[string]any)
		if n["text"] == "Private memo" {
			if memo != nil {
				t.Fatal("duplicate note")
			}
			memo = n
		}
	}
	if memo == nil {
		t.Fatal("missing note")
	}
	headers["Idempotency-Key"] = "activity-note-edit-1"
	body["id"], body["itemRevision"] = memo["id"], memo["revision"]
	post(204)
	headers["Idempotency-Key"] = "activity-note-edit-2"
	post(409)
	round := data["rounds"].([]any)[0].(map[string]any)
	body["kind"], body["id"], body["itemRevision"] = "ROUND", round["id"], round["revision"]
	body["text"] = "Second conversation"
	body["details"] = map[string]any{"place": "Office", "people": "Editor", "minutes": 1441}
	post(400)
	body["details"] = map[string]any{"place": "Office", "people": "Editor", "minutes": 45}
	post(204)
	updated := read()["rounds"].([]any)[0].(map[string]any)
	if updated["minutes"] != float64(45) || updated["people"] != "Editor" || updated["place"] != "Office" {
		t.Fatal("round fields not saved")
	}
	if !strings.Contains(env.request(t, "GET", path, nil, headers).Body.String(), "Second conversation") {
		t.Fatal("round not updated")
	}
	headers["Idempotency-Key"] = "activity-next-round-1"
	body["kind"], body["itemRevision"], body["text"] = "NEXT_ROUND", updated["revision"], "New discussion"
	if read()["nextRound"] != nil {
		t.Fatal("undated round should block creation")
	}
	post(409)
	env.database.Exec(`UPDATE "Interview" SET "at"=? WHERE id='round-1'`, "2027-01-01T00:00:00Z")
	post(409)
	env.database.Exec(`UPDATE "Interview" SET "at"=? WHERE id='round-1'`, "2026-12-19T12:00:00Z")
	env.database.Exec(`UPDATE "Application" SET "interviewEventId"='pending:change:test' WHERE id='app-sent'`)
	post(409)
	env.database.Exec(`UPDATE "Application" SET "interviewEventId"=NULL WHERE id='app-sent'`)
	if read()["nextRound"] != float64(2) {
		t.Fatal("expected round 2 at exact start boundary")
	}
	body["itemRevision"] = round["revision"]
	post(409)
	body["itemRevision"] = updated["revision"]
	post(204)
	post(204)
	result := read()
	rounds := result["rounds"].([]any)
	if len(rounds) != 2 || result["nextRound"] != nil || result["revision"] != data["revision"] {
		t.Fatal("unexpected activity after add")
	}
	added := rounds[0].(map[string]any)
	if added["round"] != float64(2) || added["at"] != nil || added["minutes"] != float64(45) || added["text"] != "New discussion" || rounds[1].(map[string]any)["text"] != "Second conversation" {
		t.Fatal("incorrect new or existing round")
	}
	headers["Idempotency-Key"] = "activity-next-round-2"
	post(409)
	env.database.Exec(`UPDATE "Application" SET "archivedAt"=? WHERE id='app-sent'`, "2026-02-01T00:00:00Z")
	post(404)
}
