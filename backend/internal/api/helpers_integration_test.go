//go:build integration

package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const (
	testSecret   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	testPassword = "argon2id:m=19456,t=2,p=1:AAAAAAAAAAAAAAAAAAAAAA:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

type testAPI struct {
	database *storetest.Env
	server   *Server
	auth     *auth.Authenticator
}

func newTestAPI(t *testing.T) *testAPI {
	t.Helper()
	database := storetest.New(t)
	authenticator, err := auth.New(testSecret, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	server, err := New(database.Store, authenticator, config.Config{
		Version:        "test",
		PairingTTL:     5 * time.Minute,
		DeviceTokenTTL: 30 * 24 * time.Hour,
	}, logger)
	if err != nil {
		t.Fatal(err)
	}
	server.now = func() time.Time { return database.Now }
	server.limiter.now = server.now
	return &testAPI{database: database, server: server, auth: authenticator}
}

func (e *testAPI) request(
	t *testing.T,
	method string,
	target string,
	body any,
	headers map[string]string,
) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != nil {
		switch value := body.(type) {
		case string:
			reader = strings.NewReader(value)
		case []byte:
			reader = bytes.NewReader(value)
		default:
			encoded, err := json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			reader = bytes.NewReader(encoded)
		}
	}
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		target = "https://dossier.example" + target
	}
	request := httptest.NewRequest(method, target, reader)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		if name == "Host" {
			request.Host = value
			continue
		}
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	e.server.ServeHTTP(response, request)
	return response
}

func decodeBody[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
		t.Fatalf("decode response %d: %v; body %s", response.Code, err, response.Body.String())
	}
	return value
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func (e *testAPI) issueToken(t *testing.T, readOnly bool) string {
	t.Helper()
	raw, err := randomid.Token("dossier_pat_")
	if err != nil {
		t.Fatal(err)
	}
	id, err := randomid.New("token_")
	if err != nil {
		t.Fatal(err)
	}
	created := e.database.Now.Add(-time.Minute).UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
	expires := e.database.Now.Add(24*time.Hour).UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
	e.database.Exec(`INSERT INTO "PersonalToken" (
		"id", "name", "hash", "readOnly", "passwordFingerprint", "expiresAt", "createdAt"
	) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		id,
		"Test "+id,
		auth.HashToken(raw),
		readOnly,
		e.auth.Fingerprint(),
		expires,
		created,
	)
	return raw
}

// The worker uses wall time, while the HTTP fixture has a fixed historical
// clock. Issue a pairing valid for both clocks.
func (e *testAPI) issueWorkerToken(t *testing.T) string {
	t.Helper()
	raw := e.issueToken(t, false)
	e.database.Exec(`UPDATE "PersonalToken" SET "expiresAt"=? WHERE hash=?`, time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano), auth.HashToken(raw))
	return raw
}

func (e *testAPI) browserCookie(t *testing.T) string {
	t.Helper()
	token, err := e.auth.EncodeSession(false, e.database.Now, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return auth.SessionCookieName() + "=" + token
}

func (e *testAPI) createPairing(t *testing.T) pairingResponse {
	t.Helper()
	response := e.request(t, http.MethodPost, "/api/mobile/v1/pairings", map[string]string{
		"deviceName": "Moto G62",
	}, nil)
	if response.Code != http.StatusCreated {
		t.Fatalf("create pairing status = %d; body %s", response.Code, response.Body.String())
	}
	return decodeBody[pairingResponse](t, response)
}

func (e *testAPI) approvePairing(t *testing.T, pairing pairingResponse) *httptest.ResponseRecorder {
	t.Helper()
	return e.request(t, http.MethodPost, "/api/mobile/v1/pairings/"+pairing.ID+"/approve", map[string]string{
		"code": pairing.Code,
	}, map[string]string{
		"Cookie":         e.browserCookie(t),
		"Origin":         "https://dossier.example",
		"Sec-Fetch-Site": "same-origin",
	})
}

func (e *testAPI) pairDevice(t *testing.T) string {
	t.Helper()
	pairing := e.createPairing(t)
	if response := e.approvePairing(t, pairing); response.Code != http.StatusNoContent {
		t.Fatalf("approve pairing status = %d; body %s", response.Code, response.Body.String())
	}
	response := e.request(t, http.MethodPost, "/api/mobile/v1/pairings/"+pairing.ID+"/exchange", map[string]string{
		"secret": pairing.Secret,
	}, nil)
	if response.Code != http.StatusOK {
		t.Fatalf("exchange pairing status = %d; body %s", response.Code, response.Body.String())
	}
	return decodeBody[exchangeResponse](t, response).Token
}
