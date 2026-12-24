//go:build integration

package api

import (
	"net/http"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestPairingRequiresApprovalAndSingleUse(t *testing.T) {
	t.Parallel()
	environment := newTestAPI(t)
	pairing := environment.createPairing(t)
	pending := environment.request(t, http.MethodPost, "/api/mobile/v1/pairings/"+pairing.ID+"/exchange", map[string]string{
		"secret": pairing.Secret,
	}, nil)
	if pending.Code != http.StatusConflict {
		t.Fatalf("pending exchange status = %d; body %s", pending.Code, pending.Body.String())
	}
	if got := decodeBody[errorResponse](t, pending).Error.Code; got != "pairing_pending" {
		t.Errorf("pending error = %s", got)
	}
	status := environment.request(t, http.MethodGet, "/api/mobile/v1/pairings/"+pairing.ID, nil, map[string]string{
		"X-Dossier-Pairing-Secret": pairing.Secret,
	})
	if status.Code != http.StatusOK || decodeBody[pairingResponse](t, status).Status != "PENDING" {
		t.Errorf("pairing status = %d; body %s", status.Code, status.Body.String())
	}
	unauthorized := environment.request(t, http.MethodPost, "/api/mobile/v1/pairings/"+pairing.ID+"/approve", map[string]string{
		"code": pairing.Code,
	}, map[string]string{"Origin": "https://dossier.example"})
	if unauthorized.Code != http.StatusUnauthorized {
		t.Errorf("approval without session = %d", unauthorized.Code)
	}
	if response := environment.approvePairing(t, pairing); response.Code != http.StatusNoContent {
		t.Fatalf("approval status = %d; body %s", response.Code, response.Body.String())
	}
	if response := environment.approvePairing(t, pairing); response.Code != http.StatusNoContent {
		t.Errorf("repeated approval status = %d", response.Code)
	}
	exchanged := environment.request(t, http.MethodPost, "/api/mobile/v1/pairings/"+pairing.ID+"/exchange", map[string]string{
		"secret": pairing.Secret,
	}, nil)
	if exchanged.Code != http.StatusOK {
		t.Fatalf("exchange status = %d; body %s", exchanged.Code, exchanged.Body.String())
	}
	capabilities := decodeBody[exchangeResponse](t, exchanged).Capabilities
	if !capabilities["applications.firstSend"] || capabilities["pdf.export"] || capabilities["session.refresh"] {
		t.Errorf("capability mismatch: %v", capabilities)
	}
	repeated := environment.request(t, http.MethodPost, "/api/mobile/v1/pairings/"+pairing.ID+"/exchange", map[string]string{
		"secret": pairing.Secret,
	}, nil)
	if repeated.Code != http.StatusConflict {
		t.Errorf("second exchange status = %d; body %s", repeated.Code, repeated.Body.String())
	}
}

func TestMobileApplicationJourney(t *testing.T) {
	t.Parallel()
	environment := newTestAPI(t)
	token := environment.pairDevice(t)
	session := environment.request(t, http.MethodGet, "/api/mobile/v1/session", nil, bearer(token))
	if session.Code != http.StatusOK {
		t.Fatalf("session status = %d; body %s", session.Code, session.Body.String())
	}
	profiles := environment.request(t, http.MethodGet, "/api/mobile/v1/profiles", nil, bearer(token))
	// The Prisma profile migration also creates the original "first" profile.
	if profiles.Code != http.StatusOK || len(decodeBody[profileListResponse](t, profiles).Items) != 3 {
		t.Fatalf("profiles = %d; body %s", profiles.Code, profiles.Body.String())
	}
	listed := environment.request(t, http.MethodGet, "/api/mobile/v1/applications?profileId=profile-1", nil, bearer(token))
	list := decodeBody[applicationListResponse](t, listed)
	if listed.Code != http.StatusOK || len(list.Items) != 1 || list.Items[0].ID != "app-sent" {
		t.Fatalf("applications = %d; body %s", listed.Code, listed.Body.String())
	}
	createBody := map[string]any{
		"posting":    "A designer for our team",
		"postingUrl": "jobs.example/42",
		"company":    "Acme",
		"role":       "Designer",
		"status":     "DRAFT",
		"deadline":   "2026-12-20",
		"note":       "Private note",
		"profileId":  "profile-1",
	}
	createHeaders := map[string]string{
		"Authorization":   "Bearer " + token,
		"Idempotency-Key": "0123456789abcdef",
	}
	createdResponse := environment.request(t, http.MethodPost, "/api/mobile/v1/applications", createBody, createHeaders)
	if createdResponse.Code != http.StatusCreated {
		t.Fatalf("create status = %d; body %s", createdResponse.Code, createdResponse.Body.String())
	}
	created := decodeBody[applicationResponse](t, createdResponse)
	if created.PostingURL != "https://jobs.example/42" || created.Deadline == nil || *created.Deadline != "2026-12-20" {
		t.Errorf("created application = %+v", created)
	}
	replayedResponse := environment.request(t, http.MethodPost, "/api/mobile/v1/applications", createBody, createHeaders)
	replayed := decodeBody[applicationResponse](t, replayedResponse)
	if replayedResponse.Code != http.StatusOK || replayedResponse.Header().Get("Idempotency-Replayed") != "true" || replayed.ID != created.ID {
		t.Errorf("replay = %d, %+v", replayedResponse.Code, replayed)
	}
	changedBody := map[string]any{}
	for key, value := range createBody {
		changedBody[key] = value
	}
	changedBody["company"] = "Different"
	changed := environment.request(t, http.MethodPost, "/api/mobile/v1/applications", changedBody, createHeaders)
	if changed.Code != http.StatusConflict {
		t.Errorf("changed idempotency payload = %d; body %s", changed.Code, changed.Body.String())
	}
	firstSend := environment.request(t, http.MethodPatch, "/api/mobile/v1/applications/"+created.ID+"/status", map[string]string{
		"profileId":         "profile-1",
		"status":            "SENT",
		"expectedUpdatedAt": created.Revision,
		"sentVia":           "PORTAL",
	}, bearer(token))
	if firstSend.Code != http.StatusOK {
		t.Fatalf("first send = %d; body %s", firstSend.Code, firstSend.Body.String())
	}
	sent := decodeBody[applicationResponse](t, firstSend)
	if sent.Status != domain.StatusSent || sent.SentAt == nil || sent.SentVia == nil || *sent.SentVia != "PORTAL" {
		t.Errorf("sent application = %+v", sent)
	}
	declinedResponse := environment.request(t, http.MethodPatch, "/api/mobile/v1/applications/"+created.ID+"/status", map[string]string{
		"profileId":         "profile-1",
		"status":            "DECLINED",
		"expectedUpdatedAt": sent.Revision,
	}, bearer(token))
	declined := decodeBody[applicationResponse](t, declinedResponse)
	if declinedResponse.Code != http.StatusOK || declined.Status != domain.StatusDeclined || declined.SentVia == nil || *declined.SentVia != "PORTAL" {
		t.Errorf("decline = %d; body %s", declinedResponse.Code, declinedResponse.Body.String())
	}
	stale := environment.request(t, http.MethodPatch, "/api/mobile/v1/applications/"+created.ID+"/status", map[string]string{
		"profileId":         "profile-1",
		"status":            "DECLINED",
		"expectedUpdatedAt": created.Revision,
	}, bearer(token))
	if stale.Code != http.StatusConflict {
		t.Errorf("stale revision = %d; body %s", stale.Code, stale.Body.String())
	}
	currentResponse := environment.request(t, http.MethodGet, "/api/mobile/v1/applications/app-sent?profileId=profile-1", nil, bearer(token))
	current := decodeBody[applicationResponse](t, currentResponse)
	interview := environment.request(t, http.MethodPatch, "/api/mobile/v1/applications/app-sent/status", map[string]string{
		"profileId":         "profile-1",
		"status":            "INTERVIEW",
		"expectedUpdatedAt": current.Revision,
	}, bearer(token))
	updated := decodeBody[applicationResponse](t, interview)
	if interview.Code != http.StatusOK || updated.FurthestStage == nil || *updated.FurthestStage != "INTERVIEW" || updated.SentAt == nil {
		t.Errorf("interview = %d; body %s", interview.Code, interview.Body.String())
	}
	var events int
	if err := environment.database.DB.QueryRow(`SELECT COUNT(*) FROM "StatusEvent" WHERE "applicationId" = 'app-sent'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 1 {
		t.Errorf("status events = %d", events)
	}
	revoked := environment.request(t, http.MethodDelete, "/api/mobile/v1/session", nil, bearer(token))
	if revoked.Code != http.StatusNoContent {
		t.Fatalf("revoke status = %d", revoked.Code)
	}
	afterRevoke := environment.request(t, http.MethodGet, "/api/mobile/v1/profiles", nil, bearer(token))
	if afterRevoke.Code != http.StatusUnauthorized {
		t.Errorf("revoked token status = %d", afterRevoke.Code)
	}
}
