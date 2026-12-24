//go:build integration

package api

import (
	"net/http"
	"testing"
	"time"
)

func TestApprovalRequiresSameOrigin(t *testing.T) {
	t.Parallel()
	environment := newTestAPI(t)
	pairing := environment.createPairing(t)
	crossOrigin := environment.request(t, http.MethodPost, "/api/mobile/v1/pairings/"+pairing.ID+"/approve", map[string]string{
		"code": pairing.Code,
	}, map[string]string{
		"Cookie": environment.browserCookie(t),
		"Origin": "https://evil.example",
	})
	if crossOrigin.Code != http.StatusForbidden {
		t.Errorf("cross-origin approval = %d", crossOrigin.Code)
	}
	missingOrigin := environment.request(t, http.MethodPost, "/api/mobile/v1/pairings/"+pairing.ID+"/approve", map[string]string{
		"code": pairing.Code,
	}, map[string]string{"Cookie": environment.browserCookie(t)})
	if missingOrigin.Code != http.StatusForbidden {
		t.Errorf("approval without Origin = %d", missingOrigin.Code)
	}
	if response := environment.approvePairing(t, pairing); response.Code != http.StatusNoContent {
		t.Errorf("same-origin approval = %d; body %s", response.Code, response.Body.String())
	}
}

func TestReadOnlyAndValidation(t *testing.T) {
	t.Parallel()
	environment := newTestAPI(t)
	readOnly := environment.issueToken(t, true)
	environment.database.Exec(`UPDATE "PersonalToken" SET "expiresAt" = NULL`)
	session := environment.request(t, http.MethodGet, "/api/mobile/v1/session", nil, bearer(readOnly))
	info := decodeBody[sessionResponse](t, session)
	if session.Code != http.StatusOK || info.ExpiresAt != nil ||
		info.Capabilities["applications.create"] || info.Capabilities["applications.status"] ||
		info.Capabilities["applications.firstSend"] || !info.Capabilities["documents.read"] {
		t.Fatalf("unexpected read-only session: %s", session.Body.String())
	}
	if response := environment.request(t, http.MethodGet, "/api/mobile/v1/profiles", nil, bearer(readOnly)); response.Code != http.StatusOK {
		t.Errorf("read-only profiles = %d", response.Code)
	}
	validBody := map[string]any{
		"company":   "Acme",
		"role":      "Designer",
		"status":    "DRAFT",
		"profileId": "profile-1",
	}
	writeHeaders := map[string]string{
		"Authorization":   "Bearer " + readOnly,
		"Idempotency-Key": "0123456789abcdef",
	}
	if response := environment.request(t, http.MethodPost, "/api/mobile/v1/applications", validBody, writeHeaders); response.Code != http.StatusForbidden || decodeBody[errorResponse](t, response).Error.Code != "read_only" {
		t.Errorf("read-only write = %d; body %s", response.Code, response.Body.String())
	}
	token := environment.issueToken(t, false)
	headers := map[string]string{
		"Authorization":   "Bearer " + token,
		"Idempotency-Key": "fedcba9876543210",
	}
	tests := []struct {
		name       string
		body       any
		headers    map[string]string
		wantStatus int
		wantCode   string
	}{
		{name: "missing idempotency key", body: validBody, headers: bearer(token), wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
		{name: "missing company and role", body: map[string]any{"status": "DRAFT"}, headers: headers, wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
		{name: "invalid url", body: map[string]any{"company": "Acme", "status": "DRAFT", "postingUrl": "ftp://example.test/job"}, headers: headers, wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
		{name: "invalid status", body: map[string]any{"company": "Acme", "status": "BOGUS"}, headers: headers, wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
		{name: "unknown field", body: `{"company":"Acme","status":"DRAFT","unknown":true}`, headers: headers, wantStatus: http.StatusBadRequest, wantCode: "invalid_json"},
		{name: "sent date required", body: map[string]any{"company": "Acme", "status": "SENT"}, headers: headers, wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
		{name: "invalid sent date", body: map[string]any{"company": "Acme", "status": "SENT", "sentOn": "yesterday"}, headers: headers, wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			response := environment.request(t, http.MethodPost, "/api/mobile/v1/applications", test.body, test.headers)
			if response.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body %s", response.Code, test.wantStatus, response.Body.String())
			}
			if got := decodeBody[errorResponse](t, response).Error.Code; got != test.wantCode {
				t.Errorf("error code = %s, want %s", got, test.wantCode)
			}
		})
	}
	firstSend := environment.request(t, http.MethodPost, "/api/mobile/v1/applications", map[string]any{
		"company": "Acme", "status": "SENT", "sentOn": "2026-12-18",
	}, map[string]string{
		"Authorization": "Bearer " + token, "Idempotency-Key": "0123456789abcdef",
	})
	if firstSend.Code != http.StatusCreated {
		t.Fatalf("first send create = %d; body %s", firstSend.Code, firstSend.Body.String())
	}
	created := decodeBody[applicationResponse](t, firstSend)
	var frozen []byte
	if err := environment.database.DB.QueryRow("SELECT \"frozen\" FROM \"Application\" WHERE \"id\" = '" + created.ID + "'").Scan(&frozen); err != nil {
		t.Fatal(err)
	}
	if len(frozen) == 0 || string(frozen) == "null" {
		t.Fatalf("first send snapshot = %s", frozen)
	}
	crossProfile := environment.request(t, http.MethodGet, "/api/mobile/v1/applications/app-sent?profileId=profile-2", nil, bearer(token))
	if crossProfile.Code != http.StatusNotFound {
		t.Errorf("cross-profile read = %d", crossProfile.Code)
	}
}

func TestExpiredPairingAndWrongSecret(t *testing.T) {
	t.Parallel()
	environment := newTestAPI(t)
	pairing := environment.createPairing(t)
	wrongStatus := environment.request(t, http.MethodGet, "/api/mobile/v1/pairings/"+pairing.ID, nil, map[string]string{
		"X-Dossier-Pairing-Secret": "wrong-secret-wrong-secret",
	})
	if wrongStatus.Code != http.StatusForbidden {
		t.Errorf("wrong pairing secret = %d", wrongStatus.Code)
	}
	expired := environment.database.Now.Add(-time.Minute).UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
	environment.database.Exec(`UPDATE "MobilePairing" SET "expiresAt" = ? WHERE "id" = ?`, expired, pairing.ID)
	status := environment.request(t, http.MethodGet, "/api/mobile/v1/pairings/"+pairing.ID, nil, map[string]string{
		"X-Dossier-Pairing-Secret": pairing.Secret,
	})
	if status.Code != http.StatusOK || decodeBody[pairingResponse](t, status).Status != "EXPIRED" {
		t.Errorf("expired status = %d; body %s", status.Code, status.Body.String())
	}
	approval := environment.approvePairing(t, pairing)
	if approval.Code != http.StatusGone || decodeBody[errorResponse](t, approval).Error.Code != "pairing_expired" {
		t.Errorf("expired approval = %d; body %s", approval.Code, approval.Body.String())
	}
}

func TestTransportAndSecurityHeaders(t *testing.T) {
	t.Parallel()
	environment := newTestAPI(t)
	environment.server.config.RequireTLS = true
	insecure := environment.request(t, http.MethodPost, "http://dossier.example/api/mobile/v1/pairings", map[string]string{}, nil)
	if insecure.Code != http.StatusBadRequest || decodeBody[errorResponse](t, insecure).Error.Code != "insecure_transport" {
		t.Errorf("insecure transport = %d; body %s", insecure.Code, insecure.Body.String())
	}
	if insecure.Header().Get("X-Content-Type-Options") != "nosniff" || insecure.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("security headers = %v", insecure.Header())
	}
	health := environment.request(t, http.MethodGet, "http://dossier.example/api/health", nil, nil)
	if health.Code != http.StatusOK {
		t.Errorf("health over local http = %d", health.Code)
	}
	environment.server.config.TrustProxy = true
	proxied := environment.request(t, http.MethodPost, "http://dossier.example/api/mobile/v1/pairings", map[string]string{}, map[string]string{
		"X-Forwarded-Proto": "https",
	})
	if proxied.Code != http.StatusCreated {
		t.Errorf("trusted https proxy = %d; body %s", proxied.Code, proxied.Body.String())
	}
}
