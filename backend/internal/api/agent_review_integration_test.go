//go:build integration

package api

import (
	"strings"
	"testing"
)

func TestAgentCandidates(t *testing.T) {
	e := newTestAPI(t)
	headers := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/agent-candidates?profileId="
	e.server.config.AgentReview = true
	e.server.config.NextInternalURL = "https://next.example.test"
	if e.request(t, "GET", path+"profile-1", nil, headers).Code != 404 {
		t.Fatal("preparation must default off")
	}
	e.server.config.AgentPrepare = true
	const rev = "2026-01-01T00:00:00Z"
	e.database.Exec(`INSERT INTO "AgentCandidate" (id,source,"externalId",title,description,complete,"dedupeKey","updatedAt") VALUES ('candidate','portal','one','Editor','Test post',true,'unique',?)`, rev)
	e.database.Exec(`INSERT INTO "AgentSearch" (id,"profileId",name,query,"updatedAt") VALUES ('search','profile-1','Editorial','{}',?)`, rev)
	e.database.Exec(`INSERT INTO "AgentCandidateSearch" (id,"candidateId","searchId","searchName") VALUES ('link','candidate','search','Editorial')`)
	check := func(profile string, visible bool) {
		res := e.request(t, "GET", path+profile, nil, headers)
		if res.Code != 200 || strings.Contains(res.Body.String(), `"candidateId":"candidate"`) != visible {
			t.Fatalf("candidate list: %d %s", res.Code, res.Body.String())
		}
	}
	check("profile-1", false)
	for _, profile := range []string{"profile-1", "profile-2"} {
		e.database.Exec(`INSERT INTO "PostingScore" (source,"externalId","profileId",score,reasons,"redFlags","scoredWith",breakdown,"updatedAt") VALUES ('portal','one',?,83,'[]','[]','test','{"factors":[],"requirements":[],"cap":null}',?)`, profile, rev)
	}
	check("profile-1", true)
	check("profile-2", false)
	e.database.Exec(`UPDATE "AgentSearch" SET "allProfiles"=true WHERE id='search'`)
	check("profile-1", false)
}

func TestAgentReviewQueue(t *testing.T) {
	e := newTestAPI(t)
	headers := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/agent-drafts"
	const scoped = path + "?profileId=profile-1"
	if e.request(t, "GET", scoped, nil, headers).Code != 404 {
		t.Fatal("review must default off")
	}
	e.server.config.AgentReview = true
	e.database.Exec(`UPDATE "Application" SET origin='AGENT',status='DRAFT',"awaitingReview"=true,"sentAt"=NULL WHERE id='app-sent'`)
	e.database.Exec(`INSERT INTO "AgentCandidate" (id,source,"externalId",title,"dedupeKey",status,"applicationId","updatedAt") VALUES ('review-1','source','external','Book editor','key','DRAFTED','app-sent',?)`, "2026-01-01T00:00:00Z")
	if e.request(t, "GET", path, nil, headers).Code != 400 {
		t.Fatal("missing profile accepted")
	}
	if e.request(t, "GET", scoped, nil, nil).Code != 401 {
		t.Fatal("no device required")
	}
	visible := func(url string, want bool) {
		res := e.request(t, "GET", url, nil, headers)
		if res.Code != 200 || strings.Contains(res.Body.String(), "review-1") != want {
			t.Fatalf("review: %s %d %s", url, res.Code, res.Body.String())
		}
	}
	visible(scoped, true)
	const docs = path + "/review-1/documents?profileId="
	if e.request(t, "GET", docs+"profile-1", nil, headers).Code != 404 {
		t.Fatal("document review must default off")
	}
	e.server.config.AgentDocuments = true
	e.database.Exec(`DELETE FROM "Document" WHERE "applicationId"='app-sent'`)
	e.database.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES ('pending-doc','app-sent','EMAIL',`+e.database.JSONPlaceholder()+`,?)`, `[{"id":"body","label":"Body","text":"Private draft"}]`, "2026-01-01T00:00:00Z")
	res := e.request(t, "GET", docs+"profile-1", nil, headers)
	if res.Code != 200 || !strings.Contains(res.Body.String(), "Private draft") || strings.Contains(res.Body.String(), "pending-doc") {
		t.Fatalf("pending documents: %d %s", res.Code, res.Body.String())
	}
	if e.request(t, "GET", docs+"profile-2", nil, headers).Code != 404 {
		t.Fatal("cross-profile documents exposed")
	}
	visible(path+"?profileId=profile-2", false)
	if e.request(t, "GET", "/api/mobile/v1/applications/app-sent?profileId=profile-1", nil, headers).Code != 404 {
		t.Fatal("pending draft leaked")
	}
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	e.server.config.NextInternalURL = "http://127.0.0.1:1"
	if e.request(t, "POST", path+"/review-1?profileId=profile-1", nil, headers).Code != 403 {
		t.Fatal("read-only decision accepted")
	}
	e.database.Exec(`UPDATE "Application" SET "archivedAt"=? WHERE id='app-sent'`, "2026-02-01T00:00:00Z")
	visible(scoped, false)
	if e.request(t, "GET", docs+"profile-1", nil, headers).Code != 404 {
		t.Fatal("archived documents exposed")
	}
}
