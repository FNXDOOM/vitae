//go:build integration

package api

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const regenerationMixedOutcomeUnknown = "Vitae restarted while this mobile rewrite was running, so its outcome is unknown. Check the document before making another change."

type regenerationMixedResponse struct {
	status int
	header http.Header
	body   []byte
}

type regenerationMixedHarness struct {
	t             *testing.T
	database      *storetest.Env
	process       *regenerationMixedProcess
	ready         regenerationMixedReady
	authenticator *auth.Authenticator
	server        *Server
	publicServer  *httptest.Server
	publicClient  *http.Client
	postgres      bool
	settingLock   *sql.Tx
	nonces        map[string]int
	signatures    map[string]int
	verified      int
	closeOnce     sync.Once
	closeErr      error
}

func newRegenerationMixedHarness(t *testing.T, database *storetest.Env, process *regenerationMixedProcess) *regenerationMixedHarness {
	t.Helper()
	authenticator, err := auth.New(testSecret, testPassword)
	if err != nil {
		t.Fatalf("create mixed authenticator: %v", err)
	}
	return &regenerationMixedHarness{
		t:             t,
		database:      database,
		process:       process,
		ready:         process.ready,
		authenticator: authenticator,
		postgres:      strings.HasPrefix(database.DatabaseURL(), "postgres://") || strings.HasPrefix(database.DatabaseURL(), "postgresql://"),
		nonces:        make(map[string]int),
		signatures:    make(map[string]int),
	}
}

func (h *regenerationMixedHarness) fail(stage string, err error) {
	h.t.Helper()
	h.t.Fatalf("%s: %s", stage, h.process.sanitized(err.Error()))
}

func (h *regenerationMixedHarness) check(condition bool, format string, args ...any) {
	h.t.Helper()
	if !condition {
		h.fail("mixed journey assertion", fmt.Errorf(format, args...))
	}
}

func (h *regenerationMixedHarness) close() error {
	h.closeOnce.Do(func() {
		var errs []error
		if err := h.unlockSettings(); err != nil {
			errs = append(errs, fmt.Errorf("release setting lock: %w", err))
		}
		if h.publicClient != nil {
			h.publicClient.CloseIdleConnections()
		}
		if h.server != nil && h.server.internalClient != nil {
			// This is the unmodified production client created by New; only its
			// idle sockets are closed during teardown.
			h.server.internalClient.CloseIdleConnections()
		}
		if h.publicServer != nil {
			closed := make(chan struct{})
			go func() {
				h.publicServer.Close()
				close(closed)
			}()
			select {
			case <-closed:
			case <-time.After(5 * time.Second):
				h.publicServer.CloseClientConnections()
				select {
				case <-closed:
				case <-time.After(2 * time.Second):
					errs = append(errs, errors.New("bounded public listener close expired"))
				}
			}
		}
		if !h.process.exited() && h.process.control != nil {
			if err := h.process.releaseAll(); err != nil {
				errs = append(errs, fmt.Errorf("release remaining provider gates: %w", err))
			}
		}
		if err := h.process.finish(); err != nil {
			errs = append(errs, err)
		}
		h.closeErr = errors.Join(errs...)
	})
	return h.closeErr
}

func (h *regenerationMixedHarness) verifyDefaultOff() {
	h.t.Helper()
	configuration, err := config.Parse(func(name string) string {
		switch name {
		case "DATABASE_URL":
			return h.database.DatabaseURL()
		case "DOSSIER_SECRET":
			return testSecret
		case "DOSSIER_PASSWORD":
			return testPassword
		case "DOSSIER_GO_VERSION":
			return "mixed-disabled"
		default:
			return ""
		}
	})
	if err != nil {
		h.fail("parse environment-absent default-off configuration", err)
	}
	h.check(!configuration.GoRegenerationEnabled && configuration.NextInternalURL == "", "environment-absent configuration enabled regeneration")
	disabled, err := New(h.database.Store, h.authenticator, configuration, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		h.fail("construct default-off Go server", err)
	}
	listener := httptest.NewServer(disabled)
	client := &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer listener.Close()
	defer client.CloseIdleConnections()
	response, err := regenerationMixedDo(client, listener.URL, http.MethodPost,
		h.startTarget(h.ready.UnitID),
		startRegenerationRequest{UnitID: h.ready.UnitID, ExpectedDocumentRevision: h.ready.OriginalRevision},
		h.publicHeaders("mixed-disabled-key-0001"),
	)
	if err != nil {
		h.fail("call default-off public listener", err)
	}
	h.check(response.status == http.StatusNotFound, "default-off public status = %d, want 404", response.status)
	h.check(response.header.Get("Location") == "", "default-off response unexpectedly redirected")
	h.assertSafeHeaders(response, false)
	h.assertCaptureCount(0)
	state, err := h.process.state()
	if err != nil {
		h.fail("read default-off helper state", err)
	}
	h.check(state.ProviderCalls == 0 && state.PendingGates == 0 && state.RouteErrors == 0, "default-off request reached helper execution")
	h.check(h.mustCount(`SELECT COUNT(*) FROM "Job"`) == 0, "default-off request created a Job")
}

func (h *regenerationMixedHarness) enable() {
	h.t.Helper()
	// These process env values are scoped to this non-parallel isolated test and
	// restored by testing.T. New installs its real internal client and real clock.
	h.t.Setenv("DATABASE_URL", h.database.DatabaseURL())
	h.t.Setenv("DOSSIER_SECRET", testSecret)
	h.t.Setenv("DOSSIER_PASSWORD", testPassword)
	h.t.Setenv("DOSSIER_GO_VERSION", "mixed-journey")
	h.t.Setenv("DOSSIER_GO_REQUIRE_TLS", "false")
	h.t.Setenv("DOSSIER_GO_TRUST_PROXY", "false")
	h.t.Setenv("DOSSIER_GO_REGENERATION_ENABLED", "true")
	h.t.Setenv("DOSSIER_NEXT_INTERNAL_URL", h.ready.Origin)
	configuration, err := config.FromEnv()
	if err != nil {
		h.fail("read isolated Go configuration", err)
	}
	server, err := New(h.database.Store, h.authenticator, configuration, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		h.fail("construct enabled Go server", err)
	}
	h.check(server.internalClient != nil, "production internal HTTP client was not installed")
	h.server = server
	h.publicClient = &http.Client{
		Timeout: 20 * time.Second,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	h.publicServer = httptest.NewServer(server)
}

func (h *regenerationMixedHarness) lockSettings() {
	h.t.Helper()
	if !h.postgres {
		// SQLite uses the real AFTER INSERT/UPDATE status-audit history instead
		// of delaying the runner; either initial projection state is valid.
		return
	}
	if h.settingLock != nil {
		h.fail("lock Setting", errors.New("a setting lock is already held"))
	}
	transaction, err := h.database.DB.BeginTx(context.Background(), nil)
	if err != nil {
		h.fail("begin Setting lock", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_, err = transaction.ExecContext(ctx, `LOCK TABLE "Setting" IN ACCESS EXCLUSIVE MODE`)
	cancel()
	if err != nil {
		_ = transaction.Rollback()
		h.fail("lock Setting against runner configuration read", err)
	}
	// Only runner concurrency reads Setting. The command and scoped projection
	// remain real and can finish, so their initial QUEUED state is observable.
	h.settingLock = transaction
}

func (h *regenerationMixedHarness) unlockSettings() error {
	if h.settingLock == nil {
		return nil
	}
	transaction := h.settingLock
	h.settingLock = nil
	if err := transaction.Rollback(); err != nil && !errors.Is(err, sql.ErrTxDone) {
		return err
	}
	return nil
}

func (h *regenerationMixedHarness) authorization() string {
	return "Bearer " + h.ready.Token
}

func (h *regenerationMixedHarness) publicHeaders(idempotencyKey string) map[string]string {
	headers := map[string]string{
		"Authorization":                h.authorization(),
		"Cookie":                       "dossier_public=mixed-public-cookie-secret",
		"X-Dossier-Internal-Timestamp": "1",
		"X-Dossier-Internal-Nonce":     "public-nonce",
		"X-Dossier-Internal-Signature": "public-signature",
	}
	if idempotencyKey != "" {
		headers["Idempotency-Key"] = idempotencyKey
	}
	return headers
}

func (h *regenerationMixedHarness) startTarget(unitID string) string {
	return "/api/mobile/v1/applications/" + url.PathEscape(h.ready.ApplicationID) +
		"/documents/" + url.PathEscape(string(h.ready.Kind)) +
		"/regenerations?profileId=" + url.QueryEscape(h.ready.ProfileID)
}

func (h *regenerationMixedHarness) documentTarget() string {
	return "/api/mobile/v1/applications/" + url.PathEscape(h.ready.ApplicationID) +
		"/documents/" + url.PathEscape(string(h.ready.Kind)) +
		"?profileId=" + url.QueryEscape(h.ready.ProfileID)
}

func (h *regenerationMixedHarness) versionsTarget() string {
	return "/api/mobile/v1/applications/" + url.PathEscape(h.ready.ApplicationID) +
		"/documents/" + url.PathEscape(string(h.ready.Kind)) +
		"/versions?profileId=" + url.QueryEscape(h.ready.ProfileID)
}

func (h *regenerationMixedHarness) versionTarget(versionID string) string {
	return "/api/mobile/v1/applications/" + url.PathEscape(h.ready.ApplicationID) +
		"/documents/" + url.PathEscape(string(h.ready.Kind)) +
		"/versions/" + url.PathEscape(versionID) +
		"?profileId=" + url.QueryEscape(h.ready.ProfileID)
}

func regenerationMixedLocation(ready regenerationMixedReady, jobID string) string {
	query := url.Values{"profileId": {ready.ProfileID}, "unitId": {ready.UnitID}}.Encode()
	return "/api/mobile/v1/applications/" + url.PathEscape(ready.ApplicationID) +
		"/documents/" + url.PathEscape(string(ready.Kind)) +
		"/regenerations/" + url.PathEscape(jobID) + "?" + query
}

func regenerationMixedDo(
	client *http.Client,
	baseURL string,
	method string,
	target string,
	body any,
	headers map[string]string,
) (regenerationMixedResponse, error) {
	var result regenerationMixedResponse
	var reader io.Reader
	if body != nil {
		switch value := body.(type) {
		case []byte:
			reader = bytes.NewReader(value)
		case string:
			reader = strings.NewReader(value)
		default:
			encoded, err := json.Marshal(body)
			if err != nil {
				return result, fmt.Errorf("encode public request: %w", err)
			}
			reader = bytes.NewReader(encoded)
		}
	}
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		target = strings.TrimSuffix(baseURL, "/") + target
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return result, fmt.Errorf("create public request: %w", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response, err := client.Do(request)
	if err != nil {
		return result, fmt.Errorf("public %s request failed", method)
	}
	defer response.Body.Close()
	payload, readErr := io.ReadAll(io.LimitReader(response.Body, 128*1024+1))
	closeErr := response.Body.Close()
	if readErr != nil {
		return result, fmt.Errorf("read public response: %w", readErr)
	}
	if closeErr != nil {
		return result, fmt.Errorf("close public response: %w", closeErr)
	}
	if len(payload) > 128*1024 {
		return result, errors.New("public response exceeded the bounded test read")
	}
	return regenerationMixedResponse{status: response.StatusCode, header: response.Header.Clone(), body: payload}, nil
}

func (h *regenerationMixedHarness) public(method, target string, body any, key string) regenerationMixedResponse {
	h.t.Helper()
	response, err := regenerationMixedDo(h.publicClient, h.publicServer.URL, method, target, body, h.publicHeaders(key))
	if err != nil {
		h.fail("real public HTTP request", err)
	}
	return response
}

func (h *regenerationMixedHarness) start(key, unitID, revision string, holdClaim bool) regenerationMixedResponse {
	h.t.Helper()
	if holdClaim {
		h.lockSettings()
		defer func() {
			if err := h.unlockSettings(); err != nil {
				h.t.Errorf("release post-start Setting lock: %s", h.process.sanitized(err.Error()))
			}
		}()
	}
	return h.public(http.MethodPost, h.startTarget(unitID), startRegenerationRequest{
		UnitID:                   unitID,
		ExpectedDocumentRevision: revision,
	}, key)
}

func (h *regenerationMixedHarness) assertSafeHeaders(response regenerationMixedResponse, allowETag bool) {
	h.t.Helper()
	h.check(response.header.Get("Cache-Control") == "private, no-store", "unsafe public Cache-Control %q", response.header.Get("Cache-Control"))
	h.check(response.header.Get("X-Content-Type-Options") == "nosniff", "missing public nosniff header")
	h.check(response.header.Get("X-Frame-Options") == "DENY", "missing public frame denial")
	h.check(response.header.Get("Authorization") == "" && response.header.Get("Set-Cookie") == "", "public response leaked a credential header")
	for _, name := range []string{"X-Dossier-Internal-Timestamp", "X-Dossier-Internal-Nonce", "X-Dossier-Internal-Signature"} {
		h.check(response.header.Get(name) == "", "public response relayed %s", name)
	}
	if !allowETag {
		h.check(response.header.Get("ETag") == "" && response.header.Get("Last-Modified") == "", "regeneration projection unexpectedly cacheable")
	}
}

func (h *regenerationMixedHarness) projectionSecrets(extra ...string) []string {
	secrets := []string{
		h.ready.Token,
		h.ready.TokenID,
		auth.HashToken(h.ready.Token),
		h.ready.DocumentID,
		h.ready.UnitLabel,
		h.ready.PromptVersion,
		h.ready.RewrittenText,
		h.ready.Origin,
		h.ready.ControlPath,
		testSecret,
		testPassword,
		regenerationMixedProviderSecret,
		auth.MobileInternalPath,
	}
	for _, unit := range h.ready.OriginalUnits {
		secrets = append(secrets, unit.Text)
	}
	return append(secrets, extra...)
}

func (h *regenerationMixedHarness) assertNoProjectionLeaks(response regenerationMixedResponse, extra ...string) {
	h.t.Helper()
	values := []string{string(response.body)}
	for _, header := range response.header {
		values = append(values, strings.Join(header, "\n"))
	}
	for _, secret := range h.projectionSecrets(extra...) {
		if secret == "" {
			continue
		}
		for _, value := range values {
			h.check(!strings.Contains(value, secret), "public regeneration projection leaked protected metadata")
		}
	}
}

func (h *regenerationMixedHarness) decodeProjection(response regenerationMixedResponse) regenerationProjection {
	h.t.Helper()
	var projection regenerationProjection
	if !validRegenerationProjectionKeys(response.body) {
		h.fail("decode public projection", errors.New("response does not have the exact ten-field shape"))
	}
	decoder := json.NewDecoder(bytes.NewReader(response.body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&projection); err != nil {
		h.fail("decode public projection", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		h.fail("decode public projection", errors.New("response contains multiple JSON values"))
	}
	if !projection.valid() {
		h.fail("decode public projection", errors.New("projection values are invalid"))
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(response.body, &fields); err != nil {
		h.fail("inspect public projection", err)
	}
	if latest, present := fields["currentLatestVersion"]; present && string(latest) != "null" {
		var nested map[string]json.RawMessage
		if err := json.Unmarshal(latest, &nested); err != nil || len(nested) != 2 || nested["id"] == nil || nested["createdAt"] == nil {
			h.fail("inspect public projection", errors.New("currentLatestVersion does not have exactly id and createdAt"))
		}
	}
	h.assertNoProjectionLeaks(response)
	return projection
}

func (h *regenerationMixedHarness) acceptStart(
	response regenerationMixedResponse,
	key string,
	unitID string,
	revision string,
	wantStatus int,
	wantReplay bool,
) regenerationProjection {
	h.t.Helper()
	h.check(response.status == wantStatus, "public start status = %d, want %d", response.status, wantStatus)
	h.assertSafeHeaders(response, false)
	projection := h.decodeProjection(response)
	h.check(response.header.Get("Location") == regenerationMixedLocation(h.ready, projection.JobID), "public start Location was not the exact scoped public location")
	h.check(!strings.Contains(response.header.Get("Location"), h.ready.Origin) && !strings.Contains(response.header.Get("Location"), auth.MobileInternalPath), "internal Location leaked publicly")
	replayed := response.header.Get("Idempotency-Replayed") == "true"
	h.check(replayed == wantReplay, "Idempotency-Replayed = %t, want %t", replayed, wantReplay)
	if !wantReplay {
		h.check(response.header.Get("Idempotency-Replayed") == "", "unexpected replay header value")
	}
	h.verifyLastCapture(regenerationInternalStart{
		Operation:                regenerationOperationStart,
		ProfileID:                h.ready.ProfileID,
		ApplicationID:            h.ready.ApplicationID,
		Kind:                     h.ready.Kind,
		UnitID:                   unitID,
		ExpectedDocumentRevision: revision,
		IdempotencyKey:           key,
	}, response)
	return projection
}

func (h *regenerationMixedHarness) acceptStatus(response regenerationMixedResponse, jobID string) regenerationProjection {
	h.t.Helper()
	h.check(response.status == http.StatusOK, "public status GET = %d, want 200", response.status)
	h.assertSafeHeaders(response, false)
	h.check(response.header.Get("Location") == "" && response.header.Get("Idempotency-Replayed") == "", "status GET leaked start-only headers")
	projection := h.decodeProjection(response)
	h.check(projection.JobID == jobID, "status projection returned a different job")
	h.verifyLastCapture(regenerationInternalStatus{
		Operation:     regenerationOperationStatus,
		ProfileID:     h.ready.ProfileID,
		ApplicationID: h.ready.ApplicationID,
		Kind:          h.ready.Kind,
		UnitID:        h.ready.UnitID,
		JobID:         jobID,
	}, response)
	return projection
}

func (h *regenerationMixedHarness) waitStatus(
	location string,
	jobID string,
	terminal func(regenerationProjection) bool,
) regenerationProjection {
	h.t.Helper()
	deadline := time.NewTimer(25 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(25 * time.Millisecond)
	defer ticker.Stop()
	for {
		response := h.public(http.MethodGet, location, nil, "")
		projection := h.acceptStatus(response, jobID)
		if terminal(projection) {
			return projection
		}
		h.check(projection.Status == "QUEUED" || projection.Status == "RUNNING", "job reached an unexpected terminal state %s while waiting", projection.Status)
		select {
		case <-deadline.C:
			h.fail("poll real public Location", errors.New("bounded terminal-status wait expired"))
		case <-ticker.C:
		}
	}
}

func (h *regenerationMixedHarness) rejectStart(
	response regenerationMixedResponse,
	wantStatus int,
	key string,
	unitID string,
	revision string,
	internalCall bool,
) {
	h.t.Helper()
	h.check(response.status == wantStatus, "rejected public start status = %d, want %d", response.status, wantStatus)
	h.assertSafeHeaders(response, false)
	h.check(response.header.Get("Location") == "" && response.header.Get("Idempotency-Replayed") == "", "rejected start leaked success headers")
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(response.body, &raw); err != nil || len(raw) != 1 || raw["error"] == nil {
		h.fail("decode public start error", errors.New("error envelope is not a single error field"))
	}
	var envelope errorResponse
	if err := json.Unmarshal(response.body, &envelope); err != nil {
		h.fail("decode public start error", err)
	}
	h.check(envelope.Error.Code == "conflict", "rejected start error code = %q, want conflict", envelope.Error.Code)
	h.assertNoProjectionLeaks(response)
	if internalCall {
		h.verifyLastCapture(regenerationInternalStart{
			Operation:                regenerationOperationStart,
			ProfileID:                h.ready.ProfileID,
			ApplicationID:            h.ready.ApplicationID,
			Kind:                     h.ready.Kind,
			UnitID:                   unitID,
			ExpectedDocumentRevision: revision,
			IdempotencyKey:           key,
		}, response)
	}
}

func (h *regenerationMixedHarness) assertCaptureCount(want int) {
	h.t.Helper()
	captures, err := h.process.captures()
	if err != nil {
		h.fail("read internal HTTP captures", err)
	}
	h.check(len(captures) == want, "internal HTTP capture count = %d, want %d", len(captures), want)
}

func (h *regenerationMixedHarness) verifyLastCapture(payload any, public regenerationMixedResponse) {
	h.t.Helper()
	captures, err := h.process.captures()
	if err != nil {
		h.fail("read internal HTTP captures", err)
	}
	h.check(len(captures) == h.verified+1, "internal HTTP calls = %d, want one new verified call after %d", len(captures), h.verified)
	capture := captures[len(captures)-1]
	body, err := capture.body()
	if err != nil {
		h.fail("verify internal HTTP capture", err)
	}
	expected, err := json.Marshal(payload)
	if err != nil {
		h.fail("encode expected internal request", err)
	}
	h.check(capture.Sequence == h.verified+1, "internal capture sequence = %d, want %d", capture.Sequence, h.verified+1)
	h.check(capture.Method == http.MethodPost && capture.Path == auth.MobileInternalPath && capture.RawQuery == "", "internal request method/path/query changed")
	h.check(capture.ContentType == "application/json", "internal Content-Type = %q", capture.ContentType)
	h.check(capture.AuthorizationPresent && !capture.CookiePresent, "internal credential forwarding was not exact")
	h.check(bytes.Equal(body, expected), "internal raw JSON differed at capture %d (length %d)", capture.Sequence, len(body))
	timestamp, err := strconv.ParseInt(capture.Timestamp, 10, 64)
	if err != nil {
		h.fail("verify internal timestamp", err)
	}
	signed := auth.MobileInternalRequest{
		Method:        capture.Method,
		Path:          capture.Path,
		Timestamp:     timestamp,
		Nonce:         capture.Nonce,
		Authorization: h.authorization(),
		Body:          body,
	}
	if err := h.authenticator.VerifyMobileInternalRequest(signed, capture.Signature, time.Now()); err != nil {
		h.fail("verify fresh internal HMAC", err)
	}
	h.check(capture.Nonce != "public-nonce" && capture.Signature != "public-signature", "public placeholder headers reached the internal hop")
	_, nonceSeen := h.nonces[capture.Nonce]
	_, signatureSeen := h.signatures[capture.Signature]
	h.check(!nonceSeen && !signatureSeen, "internal nonce or HMAC was reused at capture %d", capture.Sequence)
	h.nonces[capture.Nonce] = capture.Sequence
	h.signatures[capture.Signature] = capture.Sequence
	h.verified++
	h.assertNoProjectionLeaks(public, capture.Nonce, capture.Signature, capture.Timestamp)
}

func (h *regenerationMixedHarness) rebind(query string) string {
	if !h.postgres {
		return query
	}
	var result strings.Builder
	index := 0
	for _, character := range query {
		if character != '?' {
			result.WriteRune(character)
			continue
		}
		index++
		result.WriteString("$" + strconv.Itoa(index))
	}
	return result.String()
}

func (h *regenerationMixedHarness) mustCount(query string, args ...any) int {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var count int
	if err := h.database.DB.QueryRowContext(ctx, h.rebind(query), args...).Scan(&count); err != nil {
		h.fail("count actual database rows", err)
	}
	return count
}

type regenerationMixedJob struct {
	id            string
	typeName      string
	key           string
	applicationID string
	status        string
	step          string
	errorText     string
	input         []byte
	result        []byte
	createdAt     time.Time
	updatedAt     time.Time
	startedAt     *time.Time
	finishedAt    *time.Time
}

type regenerationMixedBinding struct {
	key        string
	tokenID    string
	operation  string
	resourceID string
}

func regenerationMixedBytes(value any) []byte {
	switch typed := value.(type) {
	case nil:
		return nil
	case []byte:
		return append([]byte(nil), typed...)
	case string:
		return []byte(typed)
	default:
		return nil
	}
}

func regenerationMixedTime(value any) (time.Time, error) {
	switch typed := value.(type) {
	case time.Time:
		return typed, nil
	case string:
		return regenerationMixedTimeText(typed)
	case []byte:
		return regenerationMixedTimeText(string(typed))
	case int64:
		return time.UnixMilli(typed).UTC(), nil
	case float64:
		return time.UnixMilli(int64(typed)).UTC(), nil
	default:
		return time.Time{}, errors.New("unsupported database timestamp type")
	}
}

func regenerationMixedTimeText(value string) (time.Time, error) {
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
		"2006-01-02",
	} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, errors.New("invalid database timestamp")
}

func regenerationMixedOptionalTime(value any) (*time.Time, error) {
	if value == nil {
		return nil, nil
	}
	parsed, err := regenerationMixedTime(value)
	if err != nil {
		return nil, err
	}
	return &parsed, nil
}

func (h *regenerationMixedHarness) mustJobs() []regenerationMixedJob {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	rows, err := h.database.DB.QueryContext(ctx, h.rebind(`SELECT "id", "type", "key", "applicationId", "status", "step", "error", "input", "result", "createdAt", "updatedAt", "startedAt", "finishedAt"
		FROM "Job" WHERE "applicationId" = ? ORDER BY "createdAt", "id"`), h.ready.ApplicationID)
	if err != nil {
		h.fail("read actual Job rows", err)
	}
	defer rows.Close()
	var jobs []regenerationMixedJob
	for rows.Next() {
		var job regenerationMixedJob
		var key, applicationID, step, errorText sql.NullString
		var input, result, createdAt, updatedAt, startedAt, finishedAt any
		if err := rows.Scan(&job.id, &job.typeName, &key, &applicationID, &job.status, &step, &errorText, &input, &result, &createdAt, &updatedAt, &startedAt, &finishedAt); err != nil {
			h.fail("scan actual Job row", err)
		}
		job.key = key.String
		job.applicationID = applicationID.String
		job.step = step.String
		job.errorText = errorText.String
		job.input = regenerationMixedBytes(input)
		job.result = regenerationMixedBytes(result)
		if bytes.Equal(bytes.TrimSpace(job.result), []byte("null")) {
			job.result = nil
		}
		if job.createdAt, err = regenerationMixedTime(createdAt); err != nil {
			h.fail("read Job createdAt", err)
		}
		if job.updatedAt, err = regenerationMixedTime(updatedAt); err != nil {
			h.fail("read Job updatedAt", err)
		}
		if job.startedAt, err = regenerationMixedOptionalTime(startedAt); err != nil {
			h.fail("read Job startedAt", err)
		}
		if job.finishedAt, err = regenerationMixedOptionalTime(finishedAt); err != nil {
			h.fail("read Job finishedAt", err)
		}
		jobs = append(jobs, job)
	}
	if err := rows.Err(); err != nil {
		h.fail("iterate actual Job rows", err)
	}
	if err := rows.Close(); err != nil {
		h.fail("close actual Job rows", err)
	}
	return jobs
}

func (h *regenerationMixedHarness) mustJob(jobID string) regenerationMixedJob {
	h.t.Helper()
	for _, job := range h.mustJobs() {
		if job.id == jobID {
			return job
		}
	}
	h.fail("read actual Job row", errors.New("job ID was not present"))
	return regenerationMixedJob{}
}

func (h *regenerationMixedHarness) mustBindings(resourceID string) []regenerationMixedBinding {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := h.database.DB.QueryContext(ctx, h.rebind(`SELECT "key", "tokenId", "operation", "resourceId" FROM "MobileRequest" WHERE "resourceId" = ? ORDER BY "key"`), resourceID)
	if err != nil {
		h.fail("read actual MobileRequest rows", err)
	}
	defer rows.Close()
	var bindings []regenerationMixedBinding
	for rows.Next() {
		var binding regenerationMixedBinding
		if err := rows.Scan(&binding.key, &binding.tokenID, &binding.operation, &binding.resourceID); err != nil {
			h.fail("scan actual MobileRequest row", err)
		}
		bindings = append(bindings, binding)
	}
	if err := rows.Err(); err != nil {
		h.fail("iterate actual MobileRequest rows", err)
	}
	if err := rows.Close(); err != nil {
		h.fail("close actual MobileRequest rows", err)
	}
	return bindings
}

func (h *regenerationMixedHarness) mustDocument() domain.Document {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	document, err := h.database.Store.GetDocument(ctx, h.ready.ApplicationID, h.ready.ProfileID, h.ready.Kind)
	if err != nil {
		h.fail("read actual Document row", err)
	}
	return document
}

func (h *regenerationMixedHarness) mustVersions() []domain.DocumentVersion {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	versions, err := h.database.Store.ListDocumentVersions(ctx, h.ready.ApplicationID, h.ready.ProfileID, h.ready.Kind)
	if err != nil {
		h.fail("read actual DocumentVersion rows", err)
	}
	return versions
}

func (h *regenerationMixedHarness) mustVersion(versionID string) domain.DocumentVersion {
	h.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	version, err := h.database.Store.GetDocumentVersion(ctx, domain.DocumentVersionScope{
		ApplicationID: h.ready.ApplicationID,
		ProfileID:     h.ready.ProfileID,
		Kind:          h.ready.Kind,
		VersionID:     versionID,
	})
	if err != nil {
		h.fail("read actual DocumentVersion detail", err)
	}
	return version
}

func (h *regenerationMixedHarness) mustState() regenerationMixedState {
	h.t.Helper()
	state, err := h.process.state()
	if err != nil {
		h.fail("read helper provider state", err)
	}
	return state
}

func (h *regenerationMixedHarness) waitProvider(call int, jobID string) regenerationMixedJob {
	h.t.Helper()
	deadline := time.NewTimer(25 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		state := h.mustState()
		job := h.mustJob(jobID)
		if state.ProviderCalls == call && state.PendingGates == 1 && job.status == "RUNNING" && job.step == "Rewriting" && job.startedAt != nil {
			h.check(state.RouteErrors == 0, "helper route error count = %d", state.RouteErrors)
			return job
		}
		h.check(state.ProviderCalls <= call, "provider call count %d exceeded expected %d", state.ProviderCalls, call)
		select {
		case <-deadline.C:
			h.fail("wait for real claim and provider gate", fmt.Errorf("bounded wait expired at provider call %d with job status %s", state.ProviderCalls, job.status))
		case <-ticker.C:
		}
	}
}

func (h *regenerationMixedHarness) verifyBinding(binding regenerationMixedBinding, key, revision string) {
	h.t.Helper()
	operationHash, err := domain.MobileOperationHash(domain.MobileOperation{
		ProfileID:                h.ready.ProfileID,
		ApplicationID:            h.ready.ApplicationID,
		UnitID:                   h.ready.UnitID,
		ExpectedDocumentRevision: revision,
		Kind:                     h.ready.Kind,
	})
	if err != nil {
		h.fail("derive expected MobileRequest operation", err)
	}
	h.check(binding.key == domain.UnitRegenerationRequestKey(h.ready.TokenID, key), "MobileRequest key did not match the real token and idempotency key")
	h.check(binding.tokenID == h.ready.TokenID && binding.resourceID != "", "MobileRequest identity binding was incorrect")
	h.check(binding.operation == domain.UnitRegenerationJobType+":"+operationHash, "MobileRequest operation binding was incorrect")
}

type regenerationMixedJobInput struct {
	ApplicationID string              `json:"applicationId"`
	Document      domain.DocumentKind `json:"document"`
	UnitID        string              `json:"unitId"`
	From          string              `json:"from"`
	MobileScope   *struct {
		ProfileID        string `json:"profileId"`
		TokenID          string `json:"tokenId"`
		DocumentRevision string `json:"documentRevision"`
	} `json:"mobileScope"`
}

func (h *regenerationMixedHarness) verifyJobInput(job regenerationMixedJob, revision, from string) {
	h.t.Helper()
	var input regenerationMixedJobInput
	if err := json.Unmarshal(job.input, &input); err != nil {
		h.fail("decode actual Job input", err)
	}
	h.check(job.typeName == domain.UnitRegenerationJobType && job.key == domain.UnitRegenerationJobKey(h.ready.ApplicationID) && job.applicationID == h.ready.ApplicationID, "actual Job identity columns were incorrect")
	h.check(input.ApplicationID == h.ready.ApplicationID && input.Document == h.ready.Kind && input.UnitID == h.ready.UnitID && input.From == from, "actual Job input did not match the requested unit and original text")
	h.check(input.MobileScope != nil, "actual Job input lost mobileScope")
	if input.MobileScope != nil {
		h.check(input.MobileScope.ProfileID == h.ready.ProfileID && input.MobileScope.TokenID == h.ready.TokenID && input.MobileScope.DocumentRevision == revision, "actual Job mobileScope did not match the verified token and revision")
	}
}

func regenerationMixedProjectionTime(value regenerationTimestamp) time.Time {
	parsed, err := domain.ParseDocumentRevision(string(value))
	if err != nil {
		return time.Time{}
	}
	return parsed
}
