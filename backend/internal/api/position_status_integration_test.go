//go:build integration

package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const searchHandle = "fixture-search<&>key"
const scoreEndpoint = "/api/mobile/v1/positions/status-post/score?profileId="
const searchEndpoint = "/api/mobile/v1/positions/search?profileId="

func seedPositionStatus(db *storetest.Env, token, profile string) {
	db.Exec(`INSERT INTO "Posting" (id,source,"externalId",company,title,description,complete,url,"updatedAt")
		VALUES ('status-post','fixture','status','Studio','Book editor','Full posting',true,'https://example.org/job',?)`, decisionStamp)
	db.Exec(`INSERT INTO "Job" (id,type,status,input,result,"updatedAt") VALUES
		('score-job','mobile-position-score','DONE','{}','{"score":82,"extra":"private"}',?),
		('search-job','portal-search','DONE','{}','{"found":7}',?)`, decisionStamp, decisionStamp)
	score := auth.HashToken(`["position-score","` + profile + `","status-post"]`)
	search := auth.HashToken(`["portal-search","` + token + `","` + profile + `","` + searchHandle + `"]`)
	db.Exec(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt") VALUES
		(?,?,'score:done','score-job',?),(?,?,?,'search-job',?)`, score, token, decisionStamp, search, token, "portal-search:"+auth.HashToken("fixture"), decisionStamp)
}

func TestStandalonePositionStatus(t *testing.T) {
	e := standaloneAPI(t)
	cfg := &e.server.config
	cfg.Positions, cfg.PositionScore, cfg.PositionSearch = true, true, true
	token := e.issueToken(t, false)
	identity, err := e.database.Store.VerifyPersonalToken(t.Context(), auth.HashToken(token), e.auth.Fingerprint(), e.database.Now)
	if err != nil {
		t.Fatal(err)
	}
	seedPositionStatus(e.database, identity.ID, "profile-1")
	writer, reader, other := bearer(token), bearer(e.issueToken(t, true)), bearer(e.issueToken(t, false))
	score, search := scoreEndpoint+"profile-1", searchEndpoint+"profile-1"
	check := func(path string, headers map[string]string, code int, want string) {
		t.Helper()
		res := e.request(t, "GET", path, nil, headers)
		if res.Code != code || want != "" && strings.TrimSpace(res.Body.String()) != want {
			t.Fatalf("%s returned %d, want %d %s", path, res.Code, code, want)
		}
	}
	check(score, writer, 404, "")
	cfg.PositionStatus = true
	check(search, writer, 400, "")
	for _, h := range []map[string]string{writer, reader, other} {
		h["Idempotency-Key"] = searchHandle
		c := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, h)).Capabilities
		if !c["positions.status"] || c["positions.score"] || c["positions.search"] {
			t.Fatal("incorrect job permissions")
		}
	}
	for _, path := range []string{score, search} {
		check(path, reader, 404, "")
		check(path, other, 404, "")
		check(path, nil, 401, "")
		check(path+"&profileId=profile-2", writer, 400, "")
		check(strings.Replace(path, "profile-1", "profile-2", 1), writer, 404, "")
		if r := e.request(t, "POST", path, map[string]any{}, writer); r.Code != 404 {
			t.Fatal("status enabled a new job")
		}
	}
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id=?`, identity.ID)
	check(score, writer, 200, `{"status":"DONE","score":82}`)
	check(search, writer, 200, `{"status":"DONE","found":7}`)
	for _, path := range []string{score, search} {
		if res := e.request(t, "POST", path, map[string]any{}, writer); res.Code != 404 {
			t.Fatalf("disabled POST %s returned %d", path, res.Code)
		}
	}
	e.database.Exec(`UPDATE "Job" SET result='{"Score":8,"Found":2}' WHERE id IN ('score-job','search-job')`)
	check(score, writer, 200, `{"status":"UNKNOWN","score":null}`)
	check(search, writer, 200, `{"status":"DONE","found":0}`)
	e.database.Exec(`UPDATE "Job" SET result='{"score":0.0,"found":3.0}' WHERE id IN ('score-job','search-job')`)
	check(score, writer, 200, `{"status":"DONE","score":0}`)
	check(search, writer, 200, `{"status":"DONE","found":3}`)
	e.database.Exec(`UPDATE "Job" SET result='{"found":-1}' WHERE id='search-job'`)
	check(search, writer, 502, "")
	writer["Idempotency-Key"] = "different-search-key"
	check(search, writer, 404, "")
	writer["Idempotency-Key"] = searchHandle
	e.database.Exec(`UPDATE "Job" SET result='{"score":101,"found":"7"}' WHERE id IN ('score-job','search-job')`)
	check(score, writer, 200, `{"status":"UNKNOWN","score":null}`)
	check(search, writer, 200, `{"status":"DONE","found":0}`)
	e.database.Exec(`UPDATE "Job" SET status='RUNNING',result=NULL WHERE id IN ('score-job','search-job')`)
	check(score, writer, 200, `{"status":"RUNNING","score":null}`)
	check(search, writer, 200, `{"status":"RUNNING","found":0}`)
	e.database.Exec(`UPDATE "Job" SET type='unrelated' WHERE id IN ('score-job','search-job')`)
	check(score, writer, 200, `{"status":"UNKNOWN","score":null}`)
	check(search, writer, 404, "")
	e.database.Exec(`DELETE FROM "Job" WHERE id IN ('score-job','search-job')`)
	check(score, writer, 200, `{"status":"UNKNOWN","score":null}`)
	check(search, writer, 404, "")
	e.database.Exec(`UPDATE "Posting" SET complete=false WHERE id='status-post'`)
	check(score, writer, 404, "")
	e.database.Exec(`UPDATE "Posting" SET complete=true, description=? WHERE id='status-post'`, "\ufeff \t")
	check(score, writer, 404, "")
	e.database.Exec(`UPDATE "Posting" SET description='Full posting', "archivedAt"="updatedAt" WHERE id='status-post'`)
	check(score, writer, 404, "")
	e.database.Exec(`DELETE FROM "PersonalToken" WHERE id=?`, identity.ID)
	check(search, writer, 401, "")
}

func TestPositionStatusHandoffHTTPS(t *testing.T) {
	runFullstackJourney(t, "position-status")
}

func verifyPositionStatusHandoff(t *testing.T, h *regenerationMixedHarness, bridge, direct *httptest.Server) {
	t.Helper()
	seedPositionStatus(h.database, h.ready.TokenID, h.ready.ProfileID)
	for _, state := range []string{"DONE", "RUNNING", "QUEUED", "FAILED", "expired"} {
		if state == "expired" {
			h.database.Exec(`DELETE FROM "Job" WHERE id IN ('score-job','search-job')`)
		} else if state != "DONE" {
			h.database.Exec(`UPDATE "Job" SET status=?,result=NULL WHERE id IN ('score-job','search-job')`, state)
		}
		for _, path := range []string{scoreEndpoint, searchEndpoint} {
			var previous string
			for _, server := range []*httptest.Server{bridge, direct} {
				res := fullstackRequest(t, server.Client(), server.URL, h, "GET", path+h.ready.ProfileID, nil, searchHandle)
				want := 200
				if state == "expired" && path == searchEndpoint {
					want = 404
				}
				if res.status != want || want == 200 && previous != "" && previous != string(res.body) {
					t.Fatalf("%s %s: response mismatch (HTTP %d)", state, path, res.status)
				}
				previous = string(res.body)
			}
		}
	}
}
