//go:build integration

package api

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const rewrittenFixture = `{"outcome":"rewritten","previous":{"id":"summary","text":"private original","label":"Summary"},"unit":{"id":"summary","text":"private rewrite","label":"Summary"}}`

func TestStandaloneRegenerationStatus(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	token := e.issueToken(t, false)
	owner := regenerationIntegrationTokenID(t, e, token)
	seed := newRegenerationIntegrationStatusSeed(t, e, "local-rewrite", owner)
	seedRegenerationIntegrationJob(t, e, seed)
	scope := seed.scope
	path := regenerationIntegrationStatusTarget(scope.ApplicationID, scope.Kind, scope.JobID, scope.ProfileID, scope.UnitID)
	headers := bearer(token)
	check := func(target string, h map[string]string, code int) regenerationProjection {
		t.Helper()
		r := e.request(t, "GET", target, nil, h)
		if r.Code != code {
			t.Fatalf("status returned %d, want %d", r.Code, code)
		}
		for _, secret := range []string{"private", owner, seed.request.operation, regenerationIntegrationPrivateText} {
			if strings.Contains(r.Body.String(), secret) {
				t.Fatal("unsafe status projection")
			}
		}
		if code != 200 {
			return regenerationProjection{}
		}
		result := decodeBody[regenerationProjection](t, r)
		if !result.valid() || result.JobID != scope.JobID || result.CurrentLatestVersion == nil {
			t.Fatal("missing status metadata")
		}
		return result
	}
	check(path, nil, 404)
	e.server.config.RegenerationStatus = true
	if r := e.request(t, "POST", regenerationIntegrationStartTarget(scope.ApplicationID, scope.Kind, scope.ProfileID), nil, headers); r.Code != 404 {
		t.Fatal("standalone started work")
	}
	check(path, nil, 401)
	check(path, bearer(e.issueToken(t, false)), 404)
	check(path+"&unitId=other", headers, 400)
	for _, part := range []string{scope.ApplicationID, scope.ProfileID, scope.UnitID, scope.JobID} {
		check(strings.Replace(path, part, "other", 1), headers, 404)
	}
	if p := check(path, headers, 200); p.Status != "QUEUED" || p.Outcome != nil {
		t.Fatal("queued job changed")
	}
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id=?`, owner)
	caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, headers)).Capabilities
	if !caps["documents.regenerationStatus"] || caps["documents.regenerateUnit"] {
		t.Fatal("incorrect read-only capabilities")
	}
	e.database.Exec(`UPDATE "Job" SET status='FAILED',error='private failure',step='private step' WHERE id=?`, scope.JobID)
	if p := check(path, headers, 200); p.Error == nil || *p.Error != "The regeneration failed." || *p.OutcomeUnknown {
		t.Fatal("incorrect failure")
	}
	e.database.Exec(`UPDATE "Job" SET error=? WHERE id=?`, regenerationMixedOutcomeUnknown, scope.JobID)
	if p := check(path, headers, 200); p.Error == nil || *p.Error != regenerationMixedOutcomeUnknown || !*p.OutcomeUnknown {
		t.Fatal("lost uncertain outcome")
	}
	e.database.Exec(`UPDATE "Job" SET status='DONE',error=NULL WHERE id=?`, scope.JobID)
	check(path, headers, 502)
	for _, bad := range []string{`{"outcome":"rewritten"}`, `{"outcome":"other"}`, `{"Outcome":"changed"}`, strings.Replace(rewrittenFixture, `"label":"Summary"`, `"label":null`, 1)} {
		e.database.Exec(`UPDATE "Job" SET result=`+e.database.JSONPlaceholder()+` WHERE id=?`, bad, scope.JobID)
		check(path, headers, 502)
	}
	e.database.Exec(`UPDATE "Job" SET result=`+e.database.JSONPlaceholder()+` WHERE id=?`, rewrittenFixture, scope.JobID)
	if p := check(path, headers, 200); p.Outcome == nil || *p.Outcome != "rewritten" {
		t.Fatal("missing rewrite outcome")
	}
	e.database.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id=?`, scope.ApplicationID)
	check(path, headers, 404)
	e.database.Exec(`UPDATE "Application" SET "awaitingReview"=false WHERE id=?`, scope.ApplicationID)
	e.database.Exec(`UPDATE "MobileRequest" SET operation='other' WHERE "resourceId"=?`, scope.JobID)
	check(path, headers, 404)
	e.database.Exec(`DELETE FROM "PersonalToken" WHERE id=?`, owner)
	check(path, headers, 401)
}

func TestRegenerationStatusHandoffHTTPS(t *testing.T) {
	runFullstackJourney(t, "regeneration-status")
}

func verifyRegenerationStatusHandoff(t *testing.T, h *regenerationMixedHarness, bridge, direct *httptest.Server) {
	t.Helper()
	f := h.ready
	e := &testAPI{database: h.database}
	scope := domain.UnitRegenerationScope{JobID: "handoff-rewrite", ApplicationID: f.ApplicationID, ProfileID: f.ProfileID, Kind: f.Kind, UnitID: f.UnitID, TokenID: f.TokenID}
	seedRegenerationIntegrationJob(t, e, newRegenerationIntegrationJobSeed(t, e, scope, f.OriginalRevision))
	path := regenerationIntegrationStatusTarget(f.ApplicationID, f.Kind, scope.JobID, f.ProfileID, f.UnitID)
	for _, tc := range []struct {
		status                string
		step, failure, result any
		code                  int
	}{
		{"QUEUED", nil, nil, nil, 200},
		{"RUNNING", "Rewriting", nil, nil, 200},
		{"FAILED", nil, "private failure", nil, 200},
		{"FAILED", nil, regenerationMixedOutcomeUnknown, nil, 200},
		{"DONE", nil, nil, `{"outcome":"changed"}`, 200},
		{"DONE", nil, nil, rewrittenFixture, 200},
		{"DONE", nil, nil, `{"outcome":"rewritten"}`, 502},
	} {
		h.database.Exec(`UPDATE "Job" SET status=?,step=?,error=?,result=`+h.database.JSONPlaceholder()+` WHERE id=?`, tc.status, tc.step, tc.failure, tc.result, scope.JobID)
		var first string
		for _, s := range []*httptest.Server{bridge, direct} {
			res := fullstackRequest(t, s.Client(), s.URL, h, "GET", path, nil, "")
			fullstackCheckHeaders(t, res)
			if res.status != tc.code || first != "" && first != string(res.body) {
				t.Fatalf("%s status mismatch: HTTP %d", tc.status, res.status)
			}
			first = string(res.body)
		}
	}
}
