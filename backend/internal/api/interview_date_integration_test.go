//go:build integration

package api

import (
	"strings"
	"testing"
	"time"
)

func seedLocalInterview(e *testAPI) {
	e.server.config.InterviewDate = true
	at := e.database.Now.Add(48 * time.Hour).Truncate(time.Millisecond).Format(time.RFC3339Nano)
	e.database.Exec(`UPDATE "Application" SET status='INTERVIEW',"furthestStage"='INTERVIEW',"nextInterviewAt"=? WHERE id='app-sent'`, at)
	e.database.Exec(`INSERT INTO "Interview" (id,"applicationId",round,"at",notes,"updatedAt") VALUES ('local-round','app-sent',1,?,'Keep this round',?)`, at, at)
}

func TestStandaloneInterviewDateRace(t *testing.T) {
	e := standaloneAPI(t)
	seedLocalInterview(e)
	writer := bearer(e.issueToken(t, false))
	const base = "/api/mobile/v1/applications/app-sent"
	row := decodeBody[applicationResponse](t, e.request(t, "GET", base+"?profileId=profile-1", nil, writer))
	body := map[string]any{"revision": row.Revision, "previous": row.NextInterviewAt, "at": nil}
	writer["Idempotency-Key"] = "concurrent-interview-clear"
	type response struct {
		code   int
		replay string
	}
	results := make(chan response, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			r := e.request(t, "POST", base+"/interview-date?profileId=profile-1", body, writer)
			results <- response{r.Code, r.Header().Get("Idempotency-Replayed")}
		}()
	}
	close(start)
	a, b := <-results, <-results
	if a.code != 204 || b.code != 204 || a.replay == b.replay || a.replay+b.replay != "true" {
		t.Fatal("race", a, b)
	}
	var cleared bool
	if err := e.database.DB.QueryRow(`SELECT EXISTS(SELECT 1 FROM "Interview" WHERE id='local-round' AND "at" IS NULL AND notes='Keep this round') AND (SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'interviewDate:%')=1`).Scan(&cleared); err != nil || !cleared {
		t.Fatal("round or receipt", err)
	}
}

func TestStandaloneInterviewDatePastRound(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.InterviewDate = true
	db := e.database
	past := db.Now.Add(-time.Hour).Truncate(time.Millisecond)
	db.Exec(`UPDATE "Application" SET status='INTERVIEW' WHERE id='app-sent'`)
	db.Exec(`INSERT INTO "Interview"(id,"applicationId",round,"at",notes,"updatedAt") VALUES ('past','app-sent',1,?,'Keep notes',?)`, past, db.Now)
	db.Exec(`INSERT INTO "Interview"(id,"applicationId",round,"at",notes,"updatedAt") VALUES ('new','app-sent',2,NULL,'New notes',?)`, db.Now)
	writer := bearer(e.issueToken(t, false))
	const base = "/api/mobile/v1/applications/app-sent"
	row := decodeBody[applicationResponse](t, e.request(t, "GET", base+"?profileId=profile-1", nil, writer))
	writer["Idempotency-Key"] = "interview-recover-past"
	r := e.request(t, "POST", base+"/interview-date?profileId=profile-1", map[string]any{"revision": row.Revision, "previous": nil, "at": past}, writer)
	if r.Code != 204 {
		t.Fatal(r.Code, r.Body)
	}
	var ok bool
	if err := db.DB.QueryRow(`SELECT COUNT(*)=1 FROM "Interview" WHERE "applicationId"='app-sent' AND "at" IS NOT NULL`).Scan(&ok); err != nil || !ok {
		t.Fatal("duplicate past date", err)
	}
}

func TestStandaloneInterviewDate(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	const base = "/api/mobile/v1/applications/app-sent"
	const path = base + "/interview-date?profileId=profile-1"
	if r := e.request(t, "POST", path, nil, nil); r.Code != 404 {
		t.Fatal("disabled route", r.Code)
	}
	e.server.config.InterviewDate = true
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	for _, h := range []map[string]string{reader, writer} {
		caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, h)).Capabilities
		if caps["applications.interviewDate"] != (h["Authorization"] == writer["Authorization"]) || caps["calendar.create"] {
			t.Fatal("local interview capability")
		}
	}
	read := func() applicationResponse {
		return decodeBody[applicationResponse](t, e.request(t, "GET", base+"?profileId=profile-1", nil, writer))
	}
	original := read()
	next := db.Now.Add(48 * time.Hour).Truncate(time.Millisecond)
	move := next.Add(time.Hour)
	change := map[string]any{"revision": original.Revision, "previous": nil, "at": next}
	post := func(key string, body any, want int, replay bool) {
		t.Helper()
		writer["Idempotency-Key"] = "local-interview-" + key
		r := e.request(t, "POST", path, body, writer)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("%s: %d want %d: %s", key, r.Code, want, r.Body)
		}
	}
	post("first", change, 409, false)
	db.Exec(`UPDATE "Application" SET status='INTERVIEW' WHERE id='app-sent'`)
	if r := e.request(t, "POST", path, change, reader); r.Code != 403 {
		t.Fatal("read only", r.Code)
	}
	if r := e.request(t, "POST", strings.Replace(path, "profile-1", "profile-2", 1), change, writer); r.Code != 404 {
		t.Fatal("profile", r.Code)
	}
	for _, fields := range []string{`"at":null`, `"previous":null`, `"previous":null,"at":"bad"`, `"previous":null,"at":null,"calendar":true`, `"previous":null,"at":null,"\u0061t":null`, `"previous":null,"at":"2030-02-29T12:00:00Z"`} {
		post("invalid", `{"revision":"`+original.Revision+`",`+fields+`}`, 400, false)
	}
	for _, id := range []string{"pending:fixture", "event-id"} {
		db.Exec(`UPDATE "Application" SET "interviewEventId"=? WHERE id='app-sent'`, id)
		post("first", change, 409, false)
	}
	db.Exec(`UPDATE "Application" SET "interviewEventId"=NULL,"interviewCalendarId"='primary' WHERE id='app-sent'`)
	post("first", change, 409, false)
	db.Exec(`UPDATE "Application" SET "interviewCalendarId"=NULL WHERE id='app-sent'`)
	db.Exec(`INSERT INTO "Interview"(id,"applicationId",round,"at",notes,"updatedAt") VALUES ('past','app-sent',1,?,'Keep notes',?)`, db.Now.Add(-time.Hour), db.Now)
	post("first", change, 204, false)
	post("first", change, 204, true)
	row := read()
	if !row.UpdatedAt.After(original.UpdatedAt) || row.NextInterviewAt == nil || !row.NextInterviewAt.Equal(next) {
		t.Fatal("first save", row)
	}
	db.Exec(`UPDATE "Interview" SET place='Office',people='Panel',notes='Check',minutes=40,prep='[{"text":"Prepare"}]' WHERE round=2`)
	change["revision"] = row.Revision
	change["at"] = move
	post("move", change, 409, false)
	change["previous"] = next
	post("first", change, 409, false)
	post("move", change, 204, false)
	moved := read()
	if moved.NextInterviewAt == nil || !moved.NextInterviewAt.Equal(move) || !moved.UpdatedAt.After(row.UpdatedAt) {
		t.Fatal("move")
	}
	change["at"] = nil
	change["previous"] = move
	post("remove", change, 409, false)
	change["revision"] = moved.Revision
	post("remove", change, 204, false)
	post("remove", change, 204, true)
	removed := read()
	if removed.NextInterviewAt != nil || !removed.UpdatedAt.After(moved.UpdatedAt) {
		t.Fatal("removal")
	}
	var ok bool
	if err := db.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM "Interview" WHERE "applicationId"='app-sent')=2
		AND EXISTS(SELECT 1 FROM "Interview" WHERE id='past' AND "at" IS NOT NULL AND notes='Keep notes')
		AND EXISTS(SELECT 1 FROM "Interview" WHERE round=2 AND "at" IS NULL AND notes='Check' AND place='Office' AND people='Panel' AND minutes=40 AND CAST(prep AS TEXT) LIKE '%Prepare%')`).Scan(&ok); err != nil || !ok {
		t.Fatal("round history changed", err)
	}
	change["revision"], change["previous"], change["at"] = removed.Revision, nil, next
	post("again", change, 204, false)
	if err := db.DB.QueryRow(`SELECT COUNT(*)=2 FROM "Interview" WHERE "applicationId"='app-sent' AND "at" IS NOT NULL`).Scan(&ok); err != nil || !ok {
		t.Fatal("round not reused", err)
	}
	db.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-sent'`)
	post("again", change, 404, false)
}
