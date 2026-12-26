//go:build integration

package api

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestWorkspaceTracking(t *testing.T) {
	e := newTestAPI(t)
	db := e.database
	h := bearer(e.issueToken(t, false))
	e.server.config.WorkspaceApplications = true
	e.server.config.WorkspacePostings = true
	e.server.config.WorkspaceStartups = true
	db.Exec(`INSERT INTO "Posting" (id,source,"externalId","updatedAt","archivedAt") VALUES ('ws-track','ADDED','ws-track',?,?)`, db.Now, db.Now)
	db.Exec(`INSERT INTO "Startup" (id,source,"externalId",company,roles,emails,links,reasons,"profileId",status,"updatedAt")
	VALUES ('ws-start','fixture','ws-start','Northwind',`+db.JSONPlaceholder()+`,`+db.JSONPlaceholder()+`,`+db.JSONPlaceholder()+`,`+db.JSONPlaceholder()+`,'profile-1','NEW',?)`, `[]`, `[]`, `[]`, `[]`, db.Now)
	for _, tc := range []struct{ area, table, field, id string }{{"postings", "Posting", "postingId", "ws-track"}, {"startups", "Startup", "startupId", "ws-start"}} {
		path := workspaceEndpoint + tc.area
		body := map[string]any{"company": "Northwind", "profileId": "profile-1", "role": "Engineer", "status": "INTERVIEW", "sentOn": "2026-12-01", "deadline": "2026-12-21", "note": "Follow up", tc.field: tc.id, "linkRevision": workspaceRevision(t, workspaceRead(t, e, path, h))}
		h["Idempotency-Key"] = "workspace-tracking-" + tc.area
		post := func(want int) {
			t.Helper()
			r := e.request(t, "POST", "/api/mobile/v1/applications", body, h)
			if r.Code != want {
				t.Fatalf("%s: %d want %d: %s", tc.area, r.Code, want, r.Body.String())
			}
		}
		db.Exec(`UPDATE "`+tc.table+`" SET company='Revised' WHERE id=?`, tc.id)
		post(409)
		body["linkRevision"] = workspaceRevision(t, workspaceRead(t, e, path, h))
		post(201)
		post(200)
		var count int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "` + tc.table + `" p JOIN "Application" a ON a.id=p."applicationId" JOIN "Note" n ON n."applicationId"=a.id WHERE a.status='INTERVIEW' AND a.frozen IS NOT NULL AND n.body='Follow up' AND a.deadline IS NOT NULL AND p.id='` + tc.id + `'`).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s link: %d %v", tc.area, count, err)
		}
		h["Idempotency-Key"] += "second"
		body["linkRevision"] = workspaceRevision(t, workspaceRead(t, e, path, h))
		post(409)
	}
}

func TestWorkspaceRecords(t *testing.T) {
	e := newTestAPI(t)
	db := e.database
	writer := bearer(e.issueToken(t, false))
	cfg := &e.server.config
	cfg.WorkspaceApplications = true
	cfg.WorkspacePostings = true
	cfg.WorkspaceGap = true
	cfg.WorkspaceJump = true
	cfg.WorkspaceDeletion = true
	read := func(area string) []map[string]any {
		view := workspaceRead(t, e, workspaceEndpoint+area, writer)
		var items []map[string]any
		if err := json.Unmarshal(view["items"], &items); err != nil {
			t.Fatal(err)
		}
		return items
	}
	n := 0
	post := func(area string, c map[string]any, want int) {
		t.Helper()
		n++
		path := workspaceEndpoint + area
		c["revision"] = workspaceRevision(t, workspaceRead(t, e, path, writer))
		key := fmt.Sprintf("workspace-record-%04d", n)
		workspacePost(t, e, path, writer, key, c, want, false)
		if want == 200 {
			workspacePost(t, e, path, writer, key, c, 200, true)
		}
	}
	count := func(query string, want int) {
		t.Helper()
		var n int
		if err := db.DB.QueryRow(query).Scan(&n); err != nil || n != want {
			t.Fatalf("%s: %d want %d: %v", query, n, want, err)
		}
	}
	db.Exec(`INSERT INTO "Application" (id,role,company,"profileId",status,"updatedAt") VALUES ('ws-app','Café manager','World','profile-1','DECLINED',?)`, db.Now)
	db.Exec(`INSERT INTO "StatusEvent" (id,"applicationId","from","to",at,"previousBoardSort") VALUES ('ws-event','ws-app','DRAFT','DECLINED',?,12)`, db.Now)
	if hits := read("jump&q=cafe%20world"); len(hits) != 1 || hits[0]["id"] != "ws-app" {
		t.Fatalf("jump: %v", hits)
	}
	db.Exec(`INSERT INTO "StatusEvent" (id,"applicationId","from","to",at) VALUES ('ws-tie','ws-app','DRAFT','DECLINED',?)`, db.Now)
	post("applications", map[string]any{"action": "UNDO", "id": "ws-app", "confirm": true}, 409)
	db.Exec(`UPDATE "StatusEvent" SET id='ev2_000000000003_00000000000000000000000000000000' WHERE id='ws-tie'`)
	post("applications", map[string]any{"action": "UNDO", "id": "ws-app", "confirm": true}, 409)
	db.Exec(`DELETE FROM "StatusEvent" WHERE "applicationId"='ws-app' AND id<>'ws-event'`)
	post("applications", map[string]any{"action": "UNDO", "id": "ws-app", "confirm": true}, 200)
	count(`SELECT COUNT(*) FROM "Application" WHERE id='ws-app' AND status='DRAFT' AND "boardSort"=12`, 1)
	count(`SELECT COUNT(*) FROM "StatusEvent" WHERE id='ws-event'`, 0)
	post("applications", map[string]any{"action": "ARCHIVE", "id": "ws-app", "archived": true}, 200)
	count(`SELECT COUNT(*) FROM "Application" WHERE id='ws-app' AND "archivedAt" IS NOT NULL`, 1)
	post("applications", map[string]any{"action": "ARCHIVE", "id": "ws-app", "archived": false}, 200)
	post("applications", map[string]any{"action": "DELETE", "id": "ws-app", "confirm": false}, 400)
	post("applications", map[string]any{"action": "DELETE", "id": "app-other", "confirm": true}, 409)
	db.Exec(`UPDATE "Application" SET "interviewEventId"='pending:test' WHERE id='ws-app'`)
	post("applications", map[string]any{"action": "DELETE", "id": "ws-app", "confirm": true}, 409)
	db.Exec(`UPDATE "Application" SET "interviewEventId"=NULL WHERE id='ws-app'`)
	stale := workspaceRevision(t, workspaceRead(t, e, workspaceEndpoint+"applications", writer))
	db.Exec(`INSERT INTO "Note" (id,"applicationId",body,"updatedAt") VALUES ('ws-note','ws-app','New note',?)`, db.Now)
	workspacePost(t, e, workspaceEndpoint+"applications", writer, "workspace-delete-stale", map[string]any{"revision": stale, "action": "DELETE", "id": "ws-app", "confirm": true}, 409, false)
	db.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash") VALUES (?,'ws-pending')`, "application:"+auth.HashToken("ws-app"))
	post("applications", map[string]any{"action": "DELETE", "id": "ws-app", "confirm": true}, 409)
	db.Exec(`DELETE FROM "GmailReplyDelivery" WHERE "bodyHash"='ws-pending'`)
	db.SeedJob(storetest.JobFixture{ID: "ws-work", Type: "regenerate-unit", Key: "ws-queue", ApplicationID: "ws-app", Status: "QUEUED", Input: `{}`})
	post("applications", map[string]any{"action": "DELETE", "id": "ws-app", "confirm": true}, 409)
	db.Exec(`UPDATE "Job" SET status='RUNNING' WHERE id='ws-work'`)
	post("applications", map[string]any{"action": "DELETE", "id": "ws-app", "confirm": true}, 409)
	db.Exec(`DELETE FROM "Job" WHERE id='ws-work'`)
	post("applications", map[string]any{"action": "DELETE", "id": "ws-app", "confirm": true}, 200)
	count(`SELECT COUNT(*) FROM "Application" WHERE id='ws-app'`, 0)
	db.Exec(`UPDATE "Application" SET "profileId"='profile-1' WHERE id='app-other'`)
	_, err := db.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID: "app-other", ProfileID: "profile-1", To: domain.StatusSent, SentVia: "PORTAL", ExpectedUpdatedAt: db.Now.Add(-24 * time.Hour), Now: db.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	count(`SELECT COUNT(*) FROM "Application" WHERE id='app-other' AND frozen IS NOT NULL AND "sentAt" IS NOT NULL`, 1)
	post("applications", map[string]any{"action": "UNDO", "id": "app-other", "confirm": true}, 200)
	count(`SELECT COUNT(*) FROM "Application" WHERE id='app-other' AND frozen IS NULL AND "sentAt" IS NULL AND "sentVia" IS NULL`, 1)
	db.Exec(`INSERT INTO "Experience" (id,"profileId",company,role,"updatedAt") VALUES ('ws-role','profile-1','World','Engineer',?)`, db.Now)
	post("gap", map[string]any{"action": "ADD", "name": "Modeling", "roleId": "missing", "evidence": "Unique line"}, 409)
	post("gap", map[string]any{"action": "ADD", "name": "Modeling", "roleId": "ws-role", "evidence": "Unique line"}, 200)
	count(`SELECT COUNT(*) FROM "ExperienceSkill" l JOIN "Skill" s ON s.id=l."skillId" JOIN "Experience" e ON e.id=l."experienceId" WHERE e.id='ws-role' AND e.bullets='Unique line' AND s.name='Modeling'`, 1)
	manual := map[string]any{"action": "ADD", "title": "Engineer", "company": "Café GmbH", "place": "Remote", "salary": "", "url": "https://www.example.org/job/?utm_medium=old", "description": "The whole text"}
	post("postings", manual, 200)
	manual["url"] = "https://example.org/job"
	manual["description"] = ""
	post("postings", manual, 200)
	count(`SELECT COUNT(*) FROM "Posting" WHERE source='ADDED' AND "matchCompany"='cafe' AND description='The whole text'`, 1)
	manual["action"] = "PASTE"
	manual["description"] = "A pasted example"
	manual["mode"] = "home office"
	post("postings", manual, 200)
	manual["description"] = "A  pasted example"
	post("postings", manual, 200)
	count(`SELECT COUNT(*) FROM "Posting" WHERE source='PASTED' AND remote=true`, 1)
	db.Exec(`INSERT INTO "Posting" (id,source,"externalId","updatedAt") VALUES ('ws-a','A','ws-a',?),('ws-b','B','ws-b',?)`, db.Now, db.Now)
	db.Exec(`UPDATE "Posting" SET "mergedIntoId"='ws-a' WHERE id='ws-b'`)
	db.Exec(`INSERT INTO "PostingSearch" (id,query,"updatedAt") VALUES ('ws-query',`+db.JSONPlaceholder()+`,?)`, `{"keywords":"cafe"}`, db.Now)
	db.Exec(`INSERT INTO "PostingFind" (id,"postingId","searchId",portal) VALUES ('ws-find','ws-a','ws-query','B')`)
	db.Exec(`INSERT INTO "PostingScore" (source,"externalId","profileId",score,reasons,"redFlags","scoredWith",breakdown,"updatedAt")
	VALUES ('A','ws-a','profile-1',83,`+db.JSONPlaceholder()+`,`+db.JSONPlaceholder()+`,'engine',`+db.JSONPlaceholder()+`,?)`, `[]`, `[]`, `{"factors":[],"cap":null,"requirements":[{"text":"Go","covered":true,"mustHave":true,"evidence":null}]}`, db.Now)
	var found bool
	for _, item := range read("postings") {
		if item["id"] == "ws-a" {
			found = item["covered"] == float64(1) && item["estimate"] == float64(83) && item["merged"] == float64(2) && fmt.Sprint(item["sources"]) == "[A B]" && fmt.Sprint(item["finds"]) == "[ws-query]"
		}
	}
	if !found {
		t.Fatal("missing score or merged search attribution")
	}
	db.Exec(`INSERT INTO "Profile" (id,name,sort,"updatedAt") VALUES ('ws-fit','Other',17,?)`, db.Now)
	db.Exec(`INSERT INTO "PostingScore" (source,"externalId","profileId",score,reasons,"redFlags","scoredWith",breakdown,"updatedAt")
	SELECT source,"externalId",'ws-fit',91,reasons,"redFlags","scoredWith",breakdown,"updatedAt" FROM "PostingScore" WHERE source='A' AND "externalId"='ws-a' AND "profileId"='profile-1'`)
	db.Exec(`UPDATE "PostingScore" SET breakdown=NULL WHERE source='A' AND "externalId"='ws-a' AND "profileId"='profile-1'`)
	found = false
	for _, item := range read("postings") {
		if item["id"] == "ws-a" {
			best, _ := item["bestFit"].(map[string]any)
			found = item["estimate"] == nil && best["estimate"] == float64(91) && len(best) == 4 && fmt.Sprint(item["findOrder"]) == "[0]"
		}
	}
	if !found {
		t.Fatal("expected anonymous best coverage and stable search order separate from selected profile")
	}
	post("postings", map[string]any{"action": "SPLIT", "id": "ws-a"}, 200)
	count(`SELECT COUNT(*) FROM "PostingFind" WHERE "postingId"='ws-b' AND "searchId"='ws-query'`, 1)
	post("postings", map[string]any{"action": "SEEN", "ids": []string{"ws-a", "ws-b"}}, 200)
	post("postings", map[string]any{"action": "SAVE", "id": "ws-a"}, 200)
	post("postings", map[string]any{"action": "DISMISS", "id": "ws-a"}, 200)
	post("postings", map[string]any{"action": "REASON", "id": "ws-a", "reason": " Too   far "}, 200)
	count(`SELECT COUNT(*) FROM "Posting" WHERE id='ws-a' AND "dismissReason"='Too far' AND "savedAt" IS NULL`, 1)
	post("postings", map[string]any{"action": "RESTORE", "id": "ws-a", "saved": true}, 200)
	post("postings", map[string]any{"action": "DELETE_SEARCH", "id": "ws-query", "confirm": true}, 200)
	count(`SELECT COUNT(*) FROM "Posting" WHERE id='ws-a' AND "dismissedAt" IS NULL AND "savedAt" IS NOT NULL`, 1)
	db.Exec(`UPDATE "Posting" SET "archivedAt"=? WHERE id IN ('ws-a','ws-b')`, db.Now)
	post("postings", map[string]any{"action": "MOVE_BACK", "ids": []string{"ws-a"}}, 200)
	post("postings", map[string]any{"action": "REMOVE", "ids": []string{"ws-b", "ws-a"}, "confirm": true}, 409)
	count(`SELECT COUNT(*) FROM "Posting" WHERE id='ws-b' AND "removedAt" IS NULL`, 1)
	post("postings", map[string]any{"action": "REMOVE", "ids": []string{"ws-b"}, "confirm": true}, 200)
	count(`SELECT COUNT(*) FROM "Posting" WHERE id='ws-b' AND "removedAt" IS NOT NULL`, 1)
}
