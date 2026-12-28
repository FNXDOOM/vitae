//go:build integration

package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const decisionStamp = "2026-01-02T00:00:00.123Z"

func pendingDecision(db *storetest.Env, profile, id, decision string) (string, map[string]string) {
	db.Exec(`INSERT INTO "Application" (id,"profileId",origin,"awaitingReview","updatedAt") VALUES (?,?,'AGENT',true,?)`, id, profile, decisionStamp)
	db.Exec(`INSERT INTO "AgentCandidate" (id,source,"externalId","dedupeKey",status,"applicationId","updatedAt",title,company,description,complete,salary,remote)
		VALUES (?,'TEST',?,?,'DRAFTED',?,?,'Designer','Studio','Private excerpt',false,'EUR 5000 per month',true)`, id, id, id, id, decisionStamp)
	db.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES (?,?,'RESUME','[]',?)`, id+"-resume", id, decisionStamp)
	return "/api/mobile/v1/agent-drafts/" + id + "?profileId=" + profile, map[string]string{
		"applicationId": id, "revision": decisionStamp, "applicationRevision": decisionStamp, "decision": decision,
	}
}

func TestStandaloneAgentDecision(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	e.server.config.AgentReview = true
	e.server.config.AgentDocuments = true
	h := bearer(e.issueToken(t, false))
	key := "standalone-decision-approve"
	h["Idempotency-Key"] = key
	path, body := pendingDecision(db, "profile-1", "pending-approve", "approve")
	check := func(target string, body any, headers map[string]string, want int, replay bool) {
		t.Helper()
		r := e.request(t, "POST", target, body, headers)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("decision got %d want %d replay=%v: %s", r.Code, want, replay, r.Body)
		}
	}
	check(path, body, h, 404, false)
	enableStandaloneDecisions(e)
	reader := bearer(e.issueToken(t, true))
	reader["Idempotency-Key"] = key
	check(path, body, reader, 403, false)
	check(strings.Replace(path, "profile-1", "profile-2", 1), body, h, 404, false)
	check(path, json.RawMessage(`{"decision":"approve","decision":"dismiss","applicationId":"pending-approve","revision":"2026-01-02T00:00:00.123Z","applicationRevision":"2026-01-02T00:00:00.123Z"}`), h, 400, false)
	for _, field := range []string{"revision", "applicationRevision"} {
		body[field] = "2026-01-02T00:00:00.124Z"
		check(path, body, h, 409, false)
		body[field] = decisionStamp
	}
	for _, change := range []string{`"archivedAt"='2026-01-02'`, `"sentAt"='2026-01-02'`, `"awaitingReview"=false`, `status='SENT'`} {
		db.Exec(`UPDATE "Application" SET ` + change + ` WHERE id='pending-approve'`)
		check(path, body, h, 409, false)
		db.Exec(`UPDATE "Application" SET "archivedAt"=NULL,"sentAt"=NULL,"awaitingReview"=true,status='DRAFT' WHERE id='pending-approve'`)
	}
	db.Exec(`INSERT INTO "Posting" (id,source,"externalId",complete,description,"updatedAt","savedAt") VALUES ('full','TEST','pending-approve',true,'Full description',?,?)`, decisionStamp, decisionStamp)
	check(path, body, h, 204, false)
	check(path, body, h, 204, true)
	body["decision"] = "dismiss"
	check(path, body, h, 409, false)
	count := func(query string, want int) {
		t.Helper()
		var n int
		if err := db.DB.QueryRow(`SELECT COUNT(*) FROM ` + query).Scan(&n); err != nil || n != want {
			t.Fatalf("expected %d rows for %s, got %d: %v", want, query, n, err)
		}
	}
	count(`"Application" WHERE id='pending-approve' AND status='DRAFT' AND "awaitingReview"=false AND "sentAt" IS NULL`, 1)
	count(`"Posting" WHERE id='full' AND complete=true AND description='Full description' AND "savedAt" IS NOT NULL AND "applicationId"='pending-approve' AND "salaryMin"=60000`, 1)
	count(`"AgentCandidate" WHERE id='pending-approve' AND status='APPROVED'`, 1)
	count(`"Document" WHERE "applicationId"='pending-approve'`, 1)
	path, body = pendingDecision(db, "profile-1", "pending-dismiss", "dismiss")
	h["Idempotency-Key"] = "standalone-decision-dismiss"
	db.Exec(`INSERT INTO "Posting" (id,source,"externalId","applicationId",complete,description,"updatedAt","savedAt") VALUES ('shared','TEST','pending-dismiss','app-other',true,'Keep this',?,?)`, decisionStamp, decisionStamp)
	db.Exec(`INSERT INTO "AgentSearch" (id,"profileId",name,query,"updatedAt") VALUES ('search','profile-1','Editorial','{}',?)`, decisionStamp)
	db.Exec(`INSERT INTO "AgentCandidateSearch" (id,"candidateId","searchId","searchName") VALUES ('link','pending-dismiss','search','Editorial')`)
	body["decision"] = "approve"
	check(path, body, h, 409, false)
	body["decision"] = "dismiss"
	check(path, body, h, 409, false)
	count(`"Posting" WHERE id='shared' AND "applicationId"='app-other' AND description='Keep this' AND "dismissedAt" IS NULL`, 1)
	count(`"Document" WHERE "applicationId"='pending-dismiss'`, 1)
	db.Exec(`UPDATE "Posting" SET "applicationId"=NULL WHERE id='shared'`)
	db.Exec(`INSERT INTO "Posting" (id,source,"externalId","applicationId","updatedAt") VALUES ('other-posting','TEST','unrelated','pending-dismiss',?)`, decisionStamp)
	body["decision"] = "approve"
	check(path, body, h, 409, false)
	body["decision"] = "dismiss"
	check(path, body, h, 409, false)
	count(`"Posting" WHERE id='other-posting' AND "applicationId"='pending-dismiss'`, 1)
	count(`"Application" WHERE id='pending-dismiss' AND "awaitingReview"=true`, 1)
	count(`"MobileRequest" WHERE operation LIKE 'agent-review:%'`, 1)
	db.Exec(`UPDATE "Posting" SET "applicationId"=NULL WHERE id='other-posting'`)
	check(path, body, h, 204, false)
	check(path, body, h, 204, true)
	count(`"Posting" WHERE id='shared' AND "dismissedAt" IS NOT NULL AND description='' AND complete=false AND "savedAt" IS NULL`, 1)
	count(`"AgentCandidate" WHERE id='pending-dismiss' AND status='DISMISSED' AND description='' AND "applicationId" IS NULL`, 1)
	count(`"AgentCandidateSearch"`, 0)
	count(`"Application" WHERE id='pending-dismiss'`, 0)
	count(`"Document" WHERE "applicationId"='pending-dismiss'`, 0)
	count(`"MobileRequest" WHERE operation LIKE 'agent-review:%'`, 2)
	count(`"EmailMessage"`, 0)
	other := bearer(e.issueToken(t, false))
	other["Idempotency-Key"] = h["Idempotency-Key"]
	check(path, body, other, 409, false)
	db.Exec(`UPDATE "PersonalToken" SET "expiresAt"=?`, db.Now.Add(-time.Hour).Format(time.RFC3339))
	check(path, body, h, 401, false)
}

func TestStandaloneAgentRace(t *testing.T) {
	e := standaloneAPI(t)
	enableStandaloneDecisions(e)
	token := e.issueToken(t, false)
	for _, same := range []bool{true, false} {
		id := "opposing"
		if same {
			id = "same"
		}
		path, body := pendingDecision(e.database, "profile-1", id, "approve")
		out := make(chan *httptest.ResponseRecorder, 2)
		start := make(chan struct{})
		for i := range 2 {
			c := map[string]string{}
			for k, v := range body {
				c[k] = v
			}
			h := bearer(token)
			h["Idempotency-Key"] = "agent-concurrent-" + id
			if !same && i == 1 {
				c["decision"] = "dismiss"
				h["Idempotency-Key"] += "-other"
			}
			go func() { <-start; out <- e.request(t, "POST", path, c, h) }()
		}
		close(start)
		var committed, replayed, conflict int
		for range 2 {
			r := <-out
			switch {
			case r.Code == 409:
				conflict++
			case r.Code == 204 && r.Header().Get("Idempotency-Replayed") == "true":
				replayed++
			case r.Code == 204:
				committed++
			default:
				t.Errorf("unexpected decision: %d", r.Code)
			}
		}
		if committed != 1 || (same && replayed != 1) || (!same && conflict != 1) {
			t.Fatal("competing decisions did not serialize")
		}
	}
}

func enableStandaloneDecisions(e *testAPI) {
	e.server.config.AgentReview = true
	e.server.config.AgentDocuments = true
	e.server.config.AgentDecisions = true
}

func TestStandaloneAgentCapabilities(t *testing.T) {
	e := standaloneAPI(t)
	enableStandaloneDecisions(e)
	e.server.config.AgentPrepare = true
	for _, readOnly := range []bool{true, false} {
		h := bearer(e.issueToken(t, readOnly))
		res := e.request(t, "GET", "/api/mobile/v1/session", nil, h)
		c := decodeBody[sessionResponse](t, res).Capabilities
		web, explicit := c["agentDrafts.web"]
		if res.Code != 200 || !explicit || web || !c["agentDrafts.documents"] || c["agentDrafts.decide"] == readOnly || c["agentDrafts.prepare"] {
			t.Fatal("unexpected standalone review permissions")
		}
	}
}

func verifyAgentDecisionHandoff(t *testing.T, h *regenerationMixedHarness, bridge, direct *httptest.Server) {
	t.Helper()
	for _, decision := range []string{"approve", "dismiss"} {
		for _, first := range []string{"bridge", "direct"} {
			id := "handoff-" + decision + "-" + first
			path, body := pendingDecision(h.database, h.ready.ProfileID, id, decision)
			writers := []*httptest.Server{bridge, direct}
			if first == "direct" {
				writers[0], writers[1] = writers[1], writers[0]
			}
			for i, writer := range writers {
				res := fullstackRequest(t, writer.Client(), writer.URL, h, "POST", path, body, "test-decision-"+id)
				if res.status != 204 || (res.header.Get("Idempotency-Replayed") == "true") != (i == 1) {
					t.Fatalf("%s attempt %d returned HTTP %d replay %q", id, i, res.status, res.header.Get("Idempotency-Replayed"))
				}
			}
			if h.mustCount(`SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"=? AND operation LIKE 'agent-review:%'`, id) != 1 {
				t.Fatal("duplicate decision receipt")
			}
			if decision == "approve" {
				if h.mustCount(`SELECT COUNT(*) FROM "Posting" p JOIN "Application" a ON a.id=p."applicationId"
					WHERE a.id=? AND a.status='DRAFT' AND a."sentAt" IS NULL AND a."awaitingReview"=false AND p."salaryMin"=60000`, id) != 1 {
					t.Fatalf("approval did not preserve draft: %s", id)
				}
			} else if h.mustCount(`SELECT COUNT(*) FROM "Application" WHERE id=?`, id) != 0 ||
				h.mustCount(`SELECT COUNT(*) FROM "Posting" WHERE "externalId"=? AND "dismissedAt" IS NOT NULL AND description=''`, id) != 1 {
				t.Fatalf("dismissal did not persist: %s", id)
			}
		}
	}
}
