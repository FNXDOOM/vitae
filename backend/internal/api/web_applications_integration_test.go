//go:build integration

package api

import "testing"

func TestWebApplicationPreferences(t *testing.T) {
	env := newTestAPI(t)
	headers := map[string]string{"Cookie": env.browserCookie(t), "Origin": "https://dossier.example"}
	post := func(operation, body string, h map[string]string, want int) {
		t.Helper()
		res := env.request(t, "POST", "/api/web/v1/applications/"+operation, body, h)
		if res.Code != want {
			t.Fatalf("%s: got %d, want %d: %s", operation, res.Code, want, res.Body.String())
		}
	}
	const view = `{"view":"list","sort":"-match","status":null}`
	const order = `{"status":"SENT","ids":["c","gone","a","c","review","app-other"]}`
	post("view", view, headers, 404)
	post("order", order, headers, 404)
	env.server.config.WebApplications = true
	post("view", view, map[string]string{"Origin": headers["Origin"]}, 401)
	post("view", view, map[string]string{"Cookie": headers["Cookie"]}, 403)
	post("view", view, map[string]string{"Cookie": "dossier_session=invalid", "Origin": headers["Origin"]}, 401)
	post("order", order, map[string]string{"Authorization": "Bearer " + env.issueToken(t, false), "Origin": headers["Origin"]}, 401)
	post("order", order, map[string]string{"Cookie": headers["Cookie"], "Origin": "https://other.example"}, 403)
	post("view", `{"view":"grid","sort":"updated"}`, headers, 400)
	post("view", `{"view":"board","sort":"-invalid"}`, headers, 400)
	post("view", `{"view":"board","sort":"sent","status":"unknown"}`, headers, 400)
	post("order", `{"status":"SENT","ids":[]}`, headers, 400)
	post("order", `{"status":"closed","ids":["a"]}`, headers, 400)
	post("view", view, headers, 204)
	post("view", `{"view":"board","sort":"updated","status":"sent"}`, headers, 204)
	post("view", `{"view":"board","sort":"updated","status":"closed"}`, headers, 204)
	post("view", `{"view":"list","sort":"-role","status":"sent"}`, headers, 204)
	var global, sort, statuses string
	err := env.database.DB.QueryRow(`SELECT (SELECT value FROM "Setting" WHERE key='applicationsView'),
		(SELECT value FROM "Setting" WHERE key='applicationsSort'),
		(SELECT value FROM "Setting" WHERE key='applicationsBoardStatuses')`).Scan(&global, &sort, &statuses)
	if err != nil || global != "list" || sort != "-role" || statuses != `["closed"]` {
		t.Fatalf("saved preferences: %q %q %q err=%v", global, sort, statuses, err)
	}

	const stamp = "2026-01-02T12:00:00Z"
	env.database.Exec(`INSERT INTO "Application" (id,status,"boardSort","awaitingReview","updatedAt") VALUES
		('a','SENT',NULL,false,?),('hidden','SENT',2,false,?),('c','SENT',3,false,?),('review','SENT',NULL,true,?)`, stamp, stamp, stamp, stamp)
	env.database.Exec(`UPDATE "Application" SET "archivedAt"=? WHERE id='hidden'`, stamp)
	post("order", order, headers, 204)
	var good int
	err = env.database.DB.QueryRow(`SELECT COUNT(*) FROM "Application" WHERE
		(id='a' AND "boardSort"=2) OR (id='hidden' AND "boardSort"=1) OR
		(id='c' AND "boardSort"=0) OR (id IN ('review','app-other') AND "boardSort" IS NULL)`).Scan(&good)
	if err != nil || good != 5 {
		t.Fatalf("incorrect order, hidden card or scope: %d: %v", good, err)
	}
	var unchanged bool
	err = env.database.DB.QueryRow(`SELECT a."updatedAt"=r."updatedAt" AND c."updatedAt"=r."updatedAt"
		FROM "Application" a, "Application" c, "Application" r WHERE a.id='a' AND c.id='c' AND r.id='review'`).Scan(&unchanged)
	if err != nil || !unchanged {
		t.Fatalf("ordering changed update time: %v", err)
	}
}
