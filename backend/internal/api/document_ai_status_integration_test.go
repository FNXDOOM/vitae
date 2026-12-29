//go:build integration

package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const savedDocumentJob = "saved-document"

func TestStandaloneDocumentAIReceipt(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	token := e.issueToken(t, false)
	owner := regenerationIntegrationTokenID(t, e, token)
	app, err := e.database.Store.GetApplication(t.Context(), "app-empty", "profile-1")
	if err != nil {
		t.Fatal(err)
	}
	const key = "document-unacknowledged-1234"
	started, err := e.database.Store.StartDocumentJob(t.Context(), store.DocumentStartRequest{
		Scope:            domain.DocumentJobScope{ApplicationID: "app-empty", ProfileID: "profile-1", Kind: domain.DocumentKindResume, TokenID: owner},
		ExpectedRevision: app.UpdatedAt.UTC().Format(time.RFC3339Nano), Now: e.database.Now, Operation: "generate", IdempotencyKey: key,
	})
	if err != nil {
		t.Fatal(err)
	}
	const path = "/api/mobile/v1/applications/app-empty/documents/RESUME/ai?profileId=profile-1"
	check := func(target, token, key string, code int, status string) {
		t.Helper()
		var h map[string]string
		if token != "" {
			h = bearer(token)
			if key != "" {
				h["Idempotency-Key"] = key
			}
		}
		r := e.request(t, "GET", target, nil, h)
		if r.Code != code || code == 200 && strings.TrimSpace(r.Body.String()) != `{"jobId":"`+started.JobID+`","status":"`+status+`"}` {
			t.Fatalf("receipt lookup HTTP %d want %d, %s", r.Code, code, status)
		}
	}
	e.server.config.DocumentAIStatus = true
	check(path, "", "", 404, "")
	e.server.config.DocumentAILookup = true
	check(path, "", "", 401, "")
	check(path, token, "", 400, "")
	check(path, token, "invalid", 400, "")
	check(path, token, key+"-other", 404, "")
	check(path, e.issueToken(t, false), key, 404, "")
	for _, field := range []string{"app-empty", "profile-1", "RESUME"} {
		other := "other"
		if field == "RESUME" {
			other = "COVER_LETTER"
		}
		check(strings.Replace(path, field, other, 1), token, key, 404, "")
	}
	check(path, token, key, 200, "QUEUED")
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id=?`, owner)
	caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, bearer(token))).Capabilities
	if !caps["documents.aiLookup"] || caps["documents.generate"] || caps["documents.refine"] {
		t.Fatal("unexpected lookup rights")
	}
	check(path, token, key, 200, "QUEUED")
	for _, phase := range []string{"COMMITTED", "QUARANTINED"} {
		e.database.Exec(`UPDATE "MobileRegenerationAttempt" SET phase=?,"providerStarted"=true,"providerStartedAt"=? WHERE "jobId"=?`, phase, decisionStamp, started.JobID)
		check(path, token, key, 200, "UNKNOWN")
	}
	e.database.Exec(`UPDATE "MobileRegenerationAttempt" SET phase='SUCCEEDED' WHERE "jobId"=?`, started.JobID)
	check(path, token, key, 200, "DONE")
	e.database.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-empty'`)
	check(path, token, key, 404, "")
	e.database.Exec(`UPDATE "Application" SET "awaitingReview"=false WHERE id='app-empty'`)
	e.database.Exec(`UPDATE "MobileRegenerationAttempt" SET phase='LEGACY_UNKNOWN',"attemptRevision"=NULL,"providerStarted"=NULL,"providerStartedAt"=NULL WHERE "jobId"=?`, started.JobID)
	check(path, token, key, 200, "UNKNOWN")
	e.database.Exec(`DELETE FROM "MobileRegenerationAttempt" WHERE "jobId"=?`, started.JobID)
	check(path, token, key, 200, "UNKNOWN")
	e.database.Exec(`UPDATE "MobileRequest" SET operation='document-ai:forged' WHERE "resourceId"=?`, started.JobID)
	check(path, token, key, 404, "")
	e.database.Exec(`DELETE FROM "PersonalToken" WHERE id=?`, owner)
	check(path, token, key, 401, "")
}

func seedDocumentAIStatus(t *testing.T, db *storetest.Env, application, profile, token string) string {
	t.Helper()
	input, err := json.Marshal(map[string]any{"request": "private instructions", "mobileScope": map[string]any{
		"applicationId": application, "profileId": profile, "tokenId": token, "kind": "RESUME",
		"expectedApplicationRevision": decisionStamp, "original": nil,
	}})
	if err != nil {
		t.Fatal(err)
	}
	db.SeedJob(storetest.JobFixture{ID: savedDocumentJob, ApplicationID: application, Key: "document", Input: string(input), Type: "write-document", Status: "DONE"})
	db.Exec(`INSERT INTO "MobileRegenerationAttempt" ("jobId","applicationId",kind,"unitId","attemptRevision",phase,"providerStarted","createdAt")
		VALUES (?,?,'DOCUMENT_AI','application',1,'SUCCEEDED',false,?)`, savedDocumentJob, application, decisionStamp)
	return "/api/mobile/v1/applications/" + application + "/documents/RESUME/ai/" + savedDocumentJob + "?profileId=" + profile
}

func TestStandaloneDocumentAIStatus(t *testing.T) {
	e := standaloneAPI(t)
	token := e.issueToken(t, false)
	owner := regenerationIntegrationTokenID(t, e, token)
	path := seedDocumentAIStatus(t, e.database, "app-sent", "profile-1", owner)
	h := bearer(token)
	check := func(target string, headers map[string]string, code int, status string) {
		t.Helper()
		res := e.request(t, "GET", target, nil, headers)
		if res.Code != code || code == 200 && strings.TrimSpace(res.Body.String()) != `{"jobId":"saved-document","status":"`+status+`"}` {
			t.Fatalf("document job HTTP %d, expected %d %s", res.Code, code, status)
		}
	}
	check(path, nil, 404, "")
	e.server.config.DocumentAIStatus = true
	check(path, nil, 401, "")
	check(path, h, 200, "DONE")
	check(path, bearer(e.issueToken(t, false)), 404, "")
	for _, field := range []string{"app-sent", "profile-1", savedDocumentJob, "RESUME"} {
		other := "other"
		if field == "RESUME" {
			other = "COVER_LETTER"
		}
		check(strings.Replace(path, field, other, 1), h, 404, "")
	}
	check(path+"&profileId=profile-1", h, 400, "")
	if e.request(t, "POST", strings.Replace(path, "/"+savedDocumentJob, "", 1), nil, h).Code != 404 {
		t.Fatal("document generation exposed")
	}
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id=?`, owner)
	caps := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, h)).Capabilities
	if !caps["documents.aiStatus"] || caps["documents.generate"] || caps["documents.refine"] {
		t.Fatal("invalid document capabilities")
	}
	e.database.Exec(`UPDATE "Application" SET "archivedAt"="updatedAt" WHERE id='app-sent'`)
	check(path, h, 404, "")
	e.database.Exec(`UPDATE "Application" SET "archivedAt"=NULL WHERE id='app-sent'`)
	e.database.Exec(`DELETE FROM "MobileRegenerationAttempt" WHERE "jobId"=?`, savedDocumentJob)
	check(path, h, 200, "UNKNOWN")
	e.database.Exec(`UPDATE "Job" SET type='regenerate-unit' WHERE id=?`, savedDocumentJob)
	check(path, h, 404, "")
	for _, original := range []string{`null`, `{"id":"d","revision":"` + decisionStamp + `"}`, `{"id":"d","revision":"broken"}`, `{"id":"d","revision":"` + decisionStamp + `","extra":true}`} {
		input := `{"mobileScope":{"applicationId":"app-sent","tokenId":"` + owner + `","profileId":"profile-1","kind":"RESUME","expectedApplicationRevision":"` + decisionStamp + `","original":` + original + `}}`
		e.database.Exec(`UPDATE "Job" SET type='refine',input=`+e.database.JSONPlaceholder()+` WHERE id=?`, input, savedDocumentJob)
		if strings.Contains(original, "broken") || strings.Contains(original, "extra") {
			check(path, h, 404, "")
		} else {
			check(path, h, 200, "UNKNOWN")
		}
	}
	e.database.Exec(`DELETE FROM "PersonalToken" WHERE id=?`, owner)
	check(path, h, 401, "")
}

func verifyDocumentAIStatusHandoff(t *testing.T, h *regenerationMixedHarness, bridge, direct *httptest.Server) {
	t.Helper()
	path := seedDocumentAIStatus(t, h.database, h.ready.ApplicationID, h.ready.ProfileID, h.ready.TokenID)
	for _, tc := range []struct {
		phase, status string
		started       bool
	}{
		{"QUEUED", "QUEUED", false}, {"PREPARING", "RUNNING", false}, {"FAILED_PRE_PROVIDER", "FAILED", false},
		{"PROVIDER_STARTED", "RUNNING", true}, {"COMMITTED", "UNKNOWN", true}, {"QUARANTINED", "UNKNOWN", true}, {"SUCCEEDED", "DONE", true},
		{"missing", "UNKNOWN", false},
	} {
		if tc.phase == "missing" {
			h.database.Exec(`DELETE FROM "MobileRegenerationAttempt" WHERE "jobId"=?`, savedDocumentJob)
		} else {
			var startedAt any
			if tc.started {
				startedAt = decisionStamp
			}
			h.database.Exec(`UPDATE "MobileRegenerationAttempt" SET phase=?,"providerStarted"=?,"providerStartedAt"=? WHERE "jobId"=?`, tc.phase, tc.started, startedAt, savedDocumentJob)
		}
		for _, s := range []*httptest.Server{bridge, direct} {
			res := fullstackRequest(t, s.Client(), s.URL, h, "GET", path, nil, "")
			fullstackCheckHeaders(t, res)
			if res.status != 200 || strings.TrimSpace(string(res.body)) != `{"jobId":"saved-document","status":"`+tc.status+`"}` {
				t.Fatalf("document phase %s HTTP %d", tc.phase, res.status)
			}
		}
	}
}
