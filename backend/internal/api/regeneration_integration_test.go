//go:build integration

package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const (
	regenerationIntegrationIDempotencyKey = "0123456789abcdef"
	regenerationIntegrationPrivateText    = "Current summary"
)

// regenerationIntegrationResponse is the complete response returned by the
// fake Next executor. In particular, replayed is deliberately independent of
// the projection so the public header relay can be tested.
type regenerationIntegrationResponse struct {
	status   int
	body     string
	replayed bool
}

type regenerationIntegrationCapture struct {
	method        string
	path          string
	rawQuery      string
	contentType   string
	authorization string
	cookie        string
	timestamp     string
	nonce         string
	signature     string
	header        http.Header
	body          []byte
	verifyErr     error
}

// regenerationIntegrationUpstream fake only the network boundary. Authentication,
// persistence, and the public handler remain the real production implementations.
type regenerationIntegrationUpstream struct {
	environment *testAPI
	server      *httptest.Server
	calls       atomic.Int32
	captures    chan regenerationIntegrationCapture

	mu        sync.Mutex
	responses []regenerationIntegrationResponse
}

type regenerationValidationRaceStore struct {
	Store
	commitReplay func()
}

func (s *regenerationValidationRaceStore) GetDocument(
	ctx context.Context,
	applicationID string,
	profileID string,
	kind domain.DocumentKind,
) (domain.Document, error) {
	document, err := s.Store.GetDocument(ctx, applicationID, profileID, kind)
	if err != nil || s.commitReplay == nil {
		return document, err
	}
	s.commitReplay()
	document.UpdatedAt = document.UpdatedAt.Add(time.Hour)
	return document, nil
}

func newRegenerationIntegrationHarness(
	t *testing.T,
	responses ...regenerationIntegrationResponse,
) (*testAPI, *regenerationIntegrationUpstream) {
	t.Helper()
	environment := newTestAPI(t)
	environment.database.SeedDocuments()
	resetRegenerationIntegrationVisibility(environment)

	upstream := &regenerationIntegrationUpstream{
		environment: environment,
		captures:    make(chan regenerationIntegrationCapture, 64),
		responses:   append([]regenerationIntegrationResponse(nil), responses...),
	}
	upstream.server = httptest.NewServer(http.HandlerFunc(upstream.serveHTTP))
	t.Cleanup(upstream.server.Close)

	// Routes are registered by newTestAPI, but regeneration configuration is
	// intentionally read for each request.
	environment.server.config.GoRegenerationEnabled = true
	environment.server.config.NextInternalURL = upstream.server.URL
	client := upstream.server.Client()
	client.Timeout = 15 * time.Second
	client.CheckRedirect = newRegenerationHTTPClient().CheckRedirect
	environment.server.internalClient = client
	return environment, upstream
}

func (u *regenerationIntegrationUpstream) serveHTTP(
	writer http.ResponseWriter,
	request *http.Request,
) {
	call := int(u.calls.Add(1))
	body, readErr := io.ReadAll(request.Body)
	capture := regenerationIntegrationCapture{
		method:        request.Method,
		path:          request.URL.Path,
		rawQuery:      request.URL.RawQuery,
		contentType:   request.Header.Get("Content-Type"),
		authorization: request.Header.Get("Authorization"),
		cookie:        request.Header.Get("Cookie"),
		timestamp:     request.Header.Get("X-Dossier-Internal-Timestamp"),
		nonce:         request.Header.Get("X-Dossier-Internal-Nonce"),
		signature:     request.Header.Get("X-Dossier-Internal-Signature"),
		header:        request.Header.Clone(),
		body:          body,
	}

	var verificationErrors []error
	if readErr != nil {
		verificationErrors = append(verificationErrors, fmt.Errorf("read body: %w", readErr))
	}
	if request.Method != http.MethodPost {
		verificationErrors = append(verificationErrors, fmt.Errorf("method = %s", request.Method))
	}
	if request.URL.Path != auth.MobileInternalPath {
		verificationErrors = append(verificationErrors, fmt.Errorf("path = %s", request.URL.Path))
	}
	timestamp, err := strconv.ParseInt(capture.timestamp, 10, 64)
	if err != nil {
		verificationErrors = append(verificationErrors, fmt.Errorf("timestamp: %w", err))
	} else {
		signed := auth.MobileInternalRequest{
			Method:        request.Method,
			Path:          request.URL.Path,
			Timestamp:     timestamp,
			Nonce:         capture.nonce,
			Authorization: capture.authorization,
			Body:          body,
		}
		if err := u.environment.auth.VerifyMobileInternalRequest(
			signed,
			capture.signature,
			u.environment.database.Now,
		); err != nil {
			verificationErrors = append(verificationErrors, err)
		}
	}
	capture.verifyErr = errors.Join(verificationErrors...)
	u.captures <- capture
	if capture.verifyErr != nil {
		writer.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(writer, `{"error":"invalid internal request"}`)
		return
	}

	response := u.responseForCall(call)
	// These headers model the internal runner's response. The public handler
	// must construct its own Location and must not relay internal headers.
	writer.Header().Set("Location", auth.MobileInternalPath+"?jobId=internal-only")
	writer.Header().Set("X-Dossier-Internal-Signature", "internal-response-secret")
	if response.replayed {
		writer.Header().Set("Idempotency-Replayed", "true")
	}
	writer.WriteHeader(response.status)
	_, _ = io.WriteString(writer, response.body)
}

func (u *regenerationIntegrationUpstream) responseForCall(call int) regenerationIntegrationResponse {
	u.mu.Lock()
	defer u.mu.Unlock()
	if len(u.responses) == 0 {
		return regenerationIntegrationResponse{status: http.StatusOK, body: validRegenerationProjection}
	}
	index := call - 1
	if index >= len(u.responses) {
		index = len(u.responses) - 1
	}
	response := u.responses[index]
	if response.status == 0 {
		response.status = http.StatusOK
	}
	if response.body == "" && response.status >= 200 && response.status < 300 {
		response.body = validRegenerationProjection
	}
	return response
}

func (u *regenerationIntegrationUpstream) nextCapture(t *testing.T) regenerationIntegrationCapture {
	t.Helper()
	select {
	case capture := <-u.captures:
		return capture
	default:
		t.Fatal("expected an internal upstream capture")
		return regenerationIntegrationCapture{}
	}
}

func (u *regenerationIntegrationUpstream) requireNoCalls(t *testing.T) {
	t.Helper()
	if calls := u.calls.Load(); calls != 0 {
		t.Fatalf("internal upstream calls = %d, want zero", calls)
	}
	select {
	case capture := <-u.captures:
		t.Fatalf("unexpected internal upstream capture: %+v", capture)
	default:
	}
}

func resetRegenerationIntegrationVisibility(environment *testAPI) {
	environment.database.Exec(`UPDATE "Application"
		SET "archivedAt" = NULL, "awaitingReview" = false
		WHERE "id" IN ('app-sent', 'app-other')`)
	environment.database.Exec(`UPDATE "Application"
		SET "archivedAt" = ?, "awaitingReview" = false
		WHERE "id" = 'app-archived'`, regenerationIntegrationTimestamp(environment.database.Now))
	environment.database.Exec(`UPDATE "Application"
		SET "archivedAt" = NULL, "awaitingReview" = true
		WHERE "id" = 'app-review'`)
}

func regenerationIntegrationTimestamp(value time.Time) string {
	return value.UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
}

func regenerationIntegrationRevision(
	t *testing.T,
	environment *testAPI,
	applicationID string,
	profileID string,
	kind domain.DocumentKind,
) string {
	t.Helper()
	document, err := environment.database.Store.GetDocument(
		t.Context(),
		applicationID,
		profileID,
		kind,
	)
	if err != nil {
		t.Fatalf("GetDocument(%s, %s, %s): %v", applicationID, profileID, kind, err)
	}
	return document.UpdatedAt.UTC().Format(time.RFC3339Nano)
}

func regenerationIntegrationTokenID(t *testing.T, environment *testAPI, raw string) string {
	t.Helper()
	rows, err := environment.database.DB.Query(`SELECT "id", "hash" FROM "PersonalToken"`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	wanted := auth.HashToken(raw)
	found := ""
	for rows.Next() {
		var id, hash string
		if err := rows.Scan(&id, &hash); err != nil {
			t.Fatal(err)
		}
		if hash == wanted {
			if found != "" {
				t.Fatal("multiple PersonalToken rows matched the raw token")
			}
			found = id
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if found == "" {
		t.Fatal("PersonalToken row for raw token not found")
	}
	return found
}

func regenerationIntegrationStartTarget(
	applicationID string,
	kind domain.DocumentKind,
	profileID string,
) string {
	return "/api/mobile/v1/applications/" + url.PathEscape(applicationID) +
		"/documents/" + url.PathEscape(string(kind)) +
		"/regenerations?profileId=" + url.QueryEscape(profileID)
}

func regenerationIntegrationStatusTarget(
	applicationID string,
	kind domain.DocumentKind,
	jobID string,
	profileID string,
	unitID string,
) string {
	query := url.Values{
		"profileId": {profileID},
		"unitId":    {unitID},
	}.Encode()
	return "/api/mobile/v1/applications/" + url.PathEscape(applicationID) +
		"/documents/" + url.PathEscape(string(kind)) +
		"/regenerations/" + url.PathEscape(jobID) + "?" + query
}

func regenerationIntegrationStartBody(unitID, revision string) map[string]string {
	return map[string]string{
		"unitId":                   unitID,
		"expectedDocumentRevision": revision,
	}
}

func regenerationIntegrationPublicHeaders(authorization, idempotencyKey string) map[string]string {
	headers := map[string]string{
		"Authorization":                authorization,
		"Cookie":                       "dossier_public=public-cookie-secret",
		"X-Dossier-Internal-Timestamp": "1",
		"X-Dossier-Internal-Nonce":     "public-nonce",
		"X-Dossier-Internal-Signature": "public-signature",
	}
	if idempotencyKey != "" {
		headers["Idempotency-Key"] = idempotencyKey
	}
	return headers
}

func regenerationIntegrationAssertCapture(
	t *testing.T,
	environment *testAPI,
	capture regenerationIntegrationCapture,
	authorization string,
) {
	t.Helper()
	if capture.verifyErr != nil {
		t.Errorf("internal request verification failed: %v", capture.verifyErr)
	}
	if capture.method != http.MethodPost || capture.path != auth.MobileInternalPath || capture.rawQuery != "" {
		t.Errorf("internal request line = %s %s?%s", capture.method, capture.path, capture.rawQuery)
	}
	if capture.contentType != "application/json" {
		t.Errorf("internal Content-Type = %q", capture.contentType)
	}
	if capture.authorization != authorization {
		t.Errorf("internal Authorization = %q, want exact public value %q", capture.authorization, authorization)
	}
	if capture.cookie != "" || capture.header.Get("Cookie") != "" {
		t.Errorf("public Cookie reached internal upstream: %q", capture.cookie)
	}
	if capture.timestamp != strconv.FormatInt(environment.database.Now.Unix(), 10) {
		t.Errorf("internal timestamp = %q, want fixed clock %d", capture.timestamp, environment.database.Now.Unix())
	}
	if len(capture.nonce) != 24 || capture.nonce == "public-nonce" {
		t.Errorf("internal nonce = %q, want a fresh 144-bit nonce", capture.nonce)
	}
	if len(capture.signature) != 43 || capture.signature == "public-signature" {
		t.Errorf("internal signature = %q, want a fresh HMAC", capture.signature)
	}
}

func regenerationIntegrationAssertProjection(
	t *testing.T,
	response *httptest.ResponseRecorder,
	wantStatus int,
	secrets ...string,
) {
	t.Helper()
	if response.Code != wantStatus {
		t.Fatalf("public status = %d, want %d; body %s", response.Code, wantStatus, response.Body.String())
	}
	var got any
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode public projection: %v; body %s", err, response.Body.String())
	}
	want := map[string]any{
		"jobId":            "job-1",
		"status":           "DONE",
		"step":             nil,
		"error":            nil,
		"jobRevision":      "2026-12-19T12:00:00.123456789Z",
		"retryable":        false,
		"outcomeUnknown":   false,
		"documentRevision": "2026-12-19T12:00:00Z",
		"currentLatestVersion": map[string]any{
			"id":        "ver-1",
			"createdAt": "2026-12-19T12:00:00Z",
		},
		"outcome": "rewritten",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("public projection = %#v, want %#v", got, want)
	}
	regenerationIntegrationAssertSafeKeys(t, got, "")
	for _, secret := range secrets {
		if secret != "" && strings.Contains(response.Body.String(), secret) {
			t.Errorf("public projection leaked %q: %s", secret, response.Body.String())
		}
	}
}

func regenerationIntegrationAssertSafeKeys(t *testing.T, value any, path string) {
	t.Helper()
	switch typed := value.(type) {
	case map[string]any:
		for key, child := range typed {
			lower := strings.ToLower(key)
			if lower == "input" || lower == "from" || lower == "result" || lower == "text" ||
				strings.HasPrefix(lower, "unit") || strings.HasPrefix(lower, "token") ||
				strings.Contains(lower, "hash") {
				t.Errorf("unsafe public projection field %s%s", path, key)
			}
			regenerationIntegrationAssertSafeKeys(t, child, path+key+".")
		}
	case []any:
		for index, child := range typed {
			regenerationIntegrationAssertSafeKeys(t, child, fmt.Sprintf("%s%d.", path, index))
		}
	}
}

func regenerationIntegrationAssertError(
	t *testing.T,
	response *httptest.ResponseRecorder,
	wantStatus int,
	wantCode string,
) errorResponse {
	t.Helper()
	if response.Code != wantStatus {
		t.Fatalf("public status = %d, want %d; body %s", response.Code, wantStatus, response.Body.String())
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &raw); err != nil {
		t.Fatalf("decode error envelope: %v; body %s", err, response.Body.String())
	}
	if len(raw) != 1 || raw["error"] == nil {
		t.Errorf("error response is not a single nested error envelope: %s", response.Body.String())
	}
	envelope := decodeBody[errorResponse](t, response)
	if envelope.Error.Code != wantCode {
		t.Errorf("error code = %q, want %q; body %s", envelope.Error.Code, wantCode, response.Body.String())
	}
	return envelope
}

func regenerationIntegrationAssertNoInternalResponseHeaders(t *testing.T, response *httptest.ResponseRecorder) {
	t.Helper()
	for _, name := range []string{
		"Location",
		"Idempotency-Replayed",
		"X-Dossier-Internal-Timestamp",
		"X-Dossier-Internal-Nonce",
		"X-Dossier-Internal-Signature",
	} {
		if value := response.Header().Get(name); value != "" {
			t.Errorf("public response relayed %s = %q", name, value)
		}
	}
}

type regenerationIntegrationMobileScope struct {
	ProfileID        string `json:"profileId"`
	TokenID          string `json:"tokenId"`
	DocumentRevision string `json:"documentRevision"`
}

type regenerationIntegrationJobInput struct {
	ApplicationID string                              `json:"applicationId"`
	Document      domain.DocumentKind                 `json:"document"`
	UnitID        string                              `json:"unitId"`
	From          string                              `json:"from"`
	MobileScope   *regenerationIntegrationMobileScope `json:"mobileScope,omitempty"`
}

type regenerationIntegrationBinding struct {
	key        string
	tokenID    string
	operation  string
	resourceID string
}

type regenerationIntegrationJobSeed struct {
	scope            domain.UnitRegenerationScope
	revision         string
	input            string
	status           string
	jobType          string
	jobKey           string
	jobApplicationID string
	request          *regenerationIntegrationBinding
}

func regenerationIntegrationScope(
	jobID string,
	applicationID string,
	profileID string,
	tokenID string,
) domain.UnitRegenerationScope {
	return domain.UnitRegenerationScope{
		JobID:         jobID,
		ProfileID:     profileID,
		ApplicationID: applicationID,
		TokenID:       tokenID,
		UnitID:        "summary",
		Kind:          domain.DocumentKindResume,
	}
}

func regenerationIntegrationJobInputJSON(
	t *testing.T,
	scope domain.UnitRegenerationScope,
	revision string,
	mobile bool,
) string {
	t.Helper()
	input := regenerationIntegrationJobInput{
		ApplicationID: scope.ApplicationID,
		Document:      scope.Kind,
		UnitID:        scope.UnitID,
		From:          regenerationIntegrationPrivateText,
	}
	if mobile {
		input.MobileScope = &regenerationIntegrationMobileScope{
			ProfileID:        scope.ProfileID,
			TokenID:          scope.TokenID,
			DocumentRevision: revision,
		}
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func regenerationIntegrationOperation(
	t *testing.T,
	scope domain.UnitRegenerationScope,
	storedRevision string,
) string {
	t.Helper()
	hash, err := domain.MobileOperationHash(domain.MobileOperation{
		ProfileID:                scope.ProfileID,
		ApplicationID:            scope.ApplicationID,
		UnitID:                   scope.UnitID,
		ExpectedDocumentRevision: storedRevision,
		Kind:                     scope.Kind,
	})
	if err != nil {
		t.Fatal(err)
	}
	return domain.UnitRegenerationJobType + ":" + hash
}

func regenerationIntegrationRequestKey(tokenID, idempotencyKey string) string {
	digest := sha256.Sum256([]byte(tokenID + "\n" + domain.UnitRegenerationJobType + "\n" + idempotencyKey))
	return fmt.Sprintf("%x", digest)
}

func newRegenerationIntegrationJobSeed(
	t *testing.T,
	environment *testAPI,
	scope domain.UnitRegenerationScope,
	storedRevision string,
) regenerationIntegrationJobSeed {
	t.Helper()
	return regenerationIntegrationJobSeed{
		scope:    scope,
		revision: storedRevision,
		input:    regenerationIntegrationJobInputJSON(t, scope, storedRevision, true),
		request: &regenerationIntegrationBinding{
			key:        "request-" + scope.JobID,
			tokenID:    scope.TokenID,
			operation:  regenerationIntegrationOperation(t, scope, storedRevision),
			resourceID: scope.JobID,
		},
	}
}

func newRegenerationIntegrationStatusSeed(
	t *testing.T,
	environment *testAPI,
	jobID string,
	tokenID string,
) regenerationIntegrationJobSeed {
	t.Helper()
	scope := regenerationIntegrationScope(jobID, "app-sent", "profile-1", tokenID)
	revision := regenerationIntegrationRevision(t, environment, "app-sent", "profile-1", domain.DocumentKindResume)
	return newRegenerationIntegrationJobSeed(t, environment, scope, revision)
}

func seedRegenerationIntegrationBinding(
	t *testing.T,
	environment *testAPI,
	binding regenerationIntegrationBinding,
) {
	t.Helper()
	environment.database.Exec(`INSERT INTO "MobileRequest" (
		"key", "tokenId", "operation", "resourceId", "createdAt"
	) VALUES (?, ?, ?, ?, ?)`,
		binding.key,
		binding.tokenID,
		binding.operation,
		binding.resourceID,
		regenerationIntegrationTimestamp(environment.database.Now),
	)
}

func seedRegenerationIntegrationJob(
	t *testing.T,
	environment *testAPI,
	seed regenerationIntegrationJobSeed,
) {
	t.Helper()
	status := seed.status
	if status == "" {
		status = "QUEUED"
	}
	jobType := seed.jobType
	if jobType == "" {
		jobType = domain.UnitRegenerationJobType
	}
	jobKey := seed.jobKey
	if jobKey == "" {
		jobKey = domain.UnitRegenerationJobKey(seed.scope.ApplicationID)
	}
	jobApplicationID := seed.jobApplicationID
	if jobApplicationID == "" {
		jobApplicationID = seed.scope.ApplicationID
	}
	createdAt := regenerationIntegrationTimestamp(environment.database.Now)
	environment.database.Exec(`INSERT INTO "Job" (
		"id", "type", "key", "applicationId", "status", "input", "createdAt", "updatedAt"
	) VALUES (?, ?, ?, ?, ?, `+environment.database.JSONPlaceholder()+`, ?, ?)`,
		seed.scope.JobID,
		jobType,
		jobKey,
		jobApplicationID,
		status,
		seed.input,
		createdAt,
		createdAt,
	)
	if seed.request != nil {
		seedRegenerationIntegrationBinding(t, environment, *seed.request)
	}
}

func regenerationIntegrationExpectedStartBody(revision string) string {
	return `{"operation":"start","profileId":"profile-1","applicationId":"app-sent","kind":"RESUME","unitId":"summary","expectedDocumentRevision":"` +
		revision + `","idempotencyKey":"` + regenerationIntegrationIDempotencyKey + `"}`
}

func regenerationIntegrationExpectedStatusBody(scope domain.UnitRegenerationScope) string {
	return `{"operation":"status","profileId":"` + scope.ProfileID +
		`","applicationId":"` + scope.ApplicationID +
		`","kind":"` + string(scope.Kind) +
		`","unitId":"` + scope.UnitID +
		`","jobId":"` + scope.JobID + `"}`
}

func regenerationIntegrationSessionCapability(t *testing.T, environment *testAPI, token string) bool {
	t.Helper()
	response := environment.request(
		t,
		http.MethodGet,
		"/api/mobile/v1/session",
		nil,
		regenerationIntegrationPublicHeaders("Bearer "+token, ""),
	)
	if response.Code != http.StatusOK {
		t.Fatalf("session status = %d; body %s", response.Code, response.Body.String())
	}
	return decodeBody[sessionResponse](t, response).Capabilities["documents.regenerateUnit"]
}

func regenerationIntegrationAssertLetterUnitAbsent(
	t *testing.T,
	environment *testAPI,
	unitID string,
) {
	t.Helper()
	var raw []byte
	if err := environment.database.DB.QueryRow(
		`SELECT "units" FROM "Document" WHERE "id" = 'doc-letter'`,
	).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var units []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &units); err != nil {
		t.Fatalf("decode cover letter units %s: %v", raw, err)
	}
	for _, unit := range units {
		if unit.ID == unitID {
			t.Fatalf("cover letter frame unit %q was materialized: %s", unitID, raw)
		}
	}
	if len(units) != 0 {
		t.Fatalf("cover letter units changed during denied start: %s", raw)
	}
}

func regenerationIntegrationRunStartSuccess(
	t *testing.T,
	upstreamResponse regenerationIntegrationResponse,
	wantStatus int,
	wantReplay string,
) {
	t.Helper()
	environment, upstream := newRegenerationIntegrationHarness(t, upstreamResponse)
	token := environment.issueToken(t, false)
	tokenID := regenerationIntegrationTokenID(t, environment, token)
	revision := regenerationIntegrationRevision(t, environment, "app-sent", "profile-1", domain.DocumentKindResume)
	scope := regenerationIntegrationScope("job-1", "app-sent", "profile-1", tokenID)
	operation := regenerationIntegrationOperation(t, scope, revision)
	authorization := "BeArEr " + token // Verify exact header preservation, not normalization.
	headers := regenerationIntegrationPublicHeaders(authorization, regenerationIntegrationIDempotencyKey)
	body := regenerationIntegrationStartBody("summary", revision)
	target := regenerationIntegrationStartTarget("app-sent", domain.DocumentKindResume, "profile-1")
	expectedLocation := "/api/mobile/v1/applications/app-sent/documents/RESUME/regenerations/job-1?profileId=profile-1&unitId=summary"

	response := environment.request(t, http.MethodPost, target, body, headers)
	regenerationIntegrationAssertProjection(t, response, wantStatus,
		token, auth.HashToken(token), operation, regenerationIntegrationPrivateText)
	if location := response.Header().Get("Location"); location != expectedLocation {
		t.Errorf("Location = %q, want exact public location %q", location, expectedLocation)
	}
	if location := response.Header().Get("Location"); strings.Contains(location, auth.MobileInternalPath) || strings.Contains(location, upstream.server.URL) {
		t.Errorf("internal Location leaked: %q", location)
	}
	if replayed := response.Header().Get("Idempotency-Replayed"); replayed != wantReplay {
		t.Errorf("Idempotency-Replayed = %q, want %q", replayed, wantReplay)
	}
	capture := upstream.nextCapture(t)
	regenerationIntegrationAssertCapture(t, environment, capture, authorization)
	expectedBody := regenerationIntegrationExpectedStartBody(revision)
	if string(capture.body) != expectedBody {
		t.Errorf("internal start body = %s, want %s", capture.body, expectedBody)
	}
	if calls := upstream.calls.Load(); calls != 1 {
		t.Errorf("internal calls = %d, want 1", calls)
	}
}

func newRegenerationIntegrationDurableReplayFixture(
	t *testing.T,
) (*testAPI, *regenerationIntegrationUpstream, string, string) {
	t.Helper()
	queuedProjection := strings.Replace(validRegenerationProjection, `"status":"DONE"`, `"status":"QUEUED"`, 1)
	queuedProjection = strings.Replace(queuedProjection, `"outcome":"rewritten"`, `"outcome":null`, 1)
	environment, upstream := newRegenerationIntegrationHarness(t, regenerationIntegrationResponse{
		status:   http.StatusOK,
		body:     queuedProjection,
		replayed: true,
	})
	token := environment.issueToken(t, false)
	tokenID := regenerationIntegrationTokenID(t, environment, token)
	revision := regenerationIntegrationRevision(t, environment, "app-sent", "profile-1", domain.DocumentKindResume)
	scope := regenerationIntegrationScope("job-1", "app-sent", "profile-1", tokenID)
	seed := newRegenerationIntegrationJobSeed(t, environment, scope, revision)
	seed.request.key = regenerationIntegrationRequestKey(tokenID, regenerationIntegrationIDempotencyKey)
	seedRegenerationIntegrationJob(t, environment, seed)
	return environment, upstream, token, revision
}

func TestRegenerationIntegrationDurableReplayPrecedesFreshness(t *testing.T) {
	environment, upstream, token, revision := newRegenerationIntegrationDurableReplayFixture(t)
	environment.database.Exec(
		`UPDATE "Document" SET "updatedAt" = ? WHERE "id" = 'doc-resume'`,
		regenerationIntegrationTimestamp(environment.database.Now.Add(-time.Hour)),
	)
	response := environment.request(
		t,
		http.MethodPost,
		regenerationIntegrationStartTarget("app-sent", domain.DocumentKindResume, "profile-1"),
		regenerationIntegrationStartBody("summary", revision),
		regenerationIntegrationPublicHeaders("Bearer "+token, regenerationIntegrationIDempotencyKey),
	)
	if response.Code != http.StatusOK {
		t.Fatalf("durable replay status = %d; body %s", response.Code, response.Body.String())
	}
	if replayed := response.Header().Get("Idempotency-Replayed"); replayed != "true" {
		t.Errorf("Idempotency-Replayed = %q", replayed)
	}
	wantLocation := "/api/mobile/v1/applications/app-sent/documents/RESUME/regenerations/job-1?profileId=profile-1&unitId=summary"
	if location := response.Header().Get("Location"); location != wantLocation {
		t.Errorf("Location = %q, want %q", location, wantLocation)
	}
	var projection map[string]any
	if err := json.Unmarshal(response.Body.Bytes(), &projection); err != nil {
		t.Fatal(err)
	}
	if projection["status"] != "QUEUED" || projection["outcome"] != nil {
		t.Errorf("projection = %#v", projection)
	}
	regenerationIntegrationAssertSafeKeys(t, projection, "")
	capture := upstream.nextCapture(t)
	regenerationIntegrationAssertCapture(t, environment, capture, "Bearer "+token)
	if expected := regenerationIntegrationExpectedStartBody(revision); string(capture.body) != expected {
		t.Errorf("internal start body = %s, want %s", capture.body, expected)
	}
	if calls := upstream.calls.Load(); calls != 1 {
		t.Errorf("internal calls = %d, want 1", calls)
	}
}

func TestRegenerationIntegrationReplayKeyPayloadConflict(t *testing.T) {
	environment, upstream, token, revision := newRegenerationIntegrationDurableReplayFixture(t)
	response := environment.request(
		t,
		http.MethodPost,
		regenerationIntegrationStartTarget("app-sent", domain.DocumentKindResume, "profile-1"),
		regenerationIntegrationStartBody("experience:1", revision),
		regenerationIntegrationPublicHeaders("Bearer "+token, regenerationIntegrationIDempotencyKey),
	)
	regenerationIntegrationAssertError(t, response, http.StatusConflict, "conflict")
	upstream.requireNoCalls(t)
}

func TestRegenerationIntegrationReplayCommittedDuringValidation(t *testing.T) {
	queuedProjection := strings.Replace(validRegenerationProjection, `"status":"DONE"`, `"status":"QUEUED"`, 1)
	queuedProjection = strings.Replace(queuedProjection, `"outcome":"rewritten"`, `"outcome":null`, 1)
	environment, upstream := newRegenerationIntegrationHarness(t, regenerationIntegrationResponse{
		status:   http.StatusOK,
		body:     queuedProjection,
		replayed: true,
	})
	token := environment.issueToken(t, false)
	tokenID := regenerationIntegrationTokenID(t, environment, token)
	revision := regenerationIntegrationRevision(t, environment, "app-sent", "profile-1", domain.DocumentKindResume)
	scope := regenerationIntegrationScope("job-1", "app-sent", "profile-1", tokenID)
	seed := newRegenerationIntegrationJobSeed(t, environment, scope, revision)
	binding := *seed.request
	binding.key = regenerationIntegrationRequestKey(tokenID, regenerationIntegrationIDempotencyKey)
	seed.request = nil
	seedRegenerationIntegrationJob(t, environment, seed)

	raceStore := &regenerationValidationRaceStore{Store: environment.server.store}
	raceStore.commitReplay = func() {
		seedRegenerationIntegrationBinding(t, environment, binding)
	}
	environment.server.store = raceStore
	response := environment.request(
		t,
		http.MethodPost,
		regenerationIntegrationStartTarget("app-sent", domain.DocumentKindResume, "profile-1"),
		regenerationIntegrationStartBody("summary", revision),
		regenerationIntegrationPublicHeaders("Bearer "+token, regenerationIntegrationIDempotencyKey),
	)
	if response.Code != http.StatusOK {
		t.Fatalf("replay committed during validation returned %d; body %s", response.Code, response.Body.String())
	}
	if replayed := response.Header().Get("Idempotency-Replayed"); replayed != "true" {
		t.Errorf("Idempotency-Replayed = %q", replayed)
	}
	capture := upstream.nextCapture(t)
	regenerationIntegrationAssertCapture(t, environment, capture, "Bearer "+token)
	if expected := regenerationIntegrationExpectedStartBody(revision); string(capture.body) != expected {
		t.Errorf("internal start body = %s, want %s", capture.body, expected)
	}
	if calls := upstream.calls.Load(); calls != 1 {
		t.Errorf("internal calls = %d, want 1", calls)
	}
}

func TestRegenerationIntegrationStartReplayAndProjection(t *testing.T) {
	tests := []struct {
		name       string
		response   regenerationIntegrationResponse
		wantStatus int
		wantReplay string
	}{
		{
			name:       "created",
			response:   regenerationIntegrationResponse{status: http.StatusAccepted, body: validRegenerationProjection},
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "durable replay",
			response:   regenerationIntegrationResponse{status: http.StatusOK, body: validRegenerationProjection, replayed: true},
			wantStatus: http.StatusOK,
			wantReplay: "true",
		},
		{
			name:       "compatible dedup",
			response:   regenerationIntegrationResponse{status: http.StatusOK, body: validRegenerationProjection},
			wantStatus: http.StatusOK,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			regenerationIntegrationRunStartSuccess(t, test.response, test.wantStatus, test.wantReplay)
		})
	}
}

func TestRegenerationIntegrationStartUsesFreshInternalNonces(t *testing.T) {
	environment, upstream := newRegenerationIntegrationHarness(t,
		regenerationIntegrationResponse{status: http.StatusAccepted, body: validRegenerationProjection},
		regenerationIntegrationResponse{status: http.StatusOK, body: validRegenerationProjection},
	)
	token := environment.issueToken(t, false)
	revision := regenerationIntegrationRevision(t, environment, "app-sent", "profile-1", domain.DocumentKindResume)
	headers := regenerationIntegrationPublicHeaders("Bearer "+token, regenerationIntegrationIDempotencyKey)
	body := regenerationIntegrationStartBody("summary", revision)
	target := regenerationIntegrationStartTarget("app-sent", domain.DocumentKindResume, "profile-1")
	wantStatuses := []int{http.StatusAccepted, http.StatusOK}
	nonces := make([]string, 0, len(wantStatuses))
	for index, wantStatus := range wantStatuses {
		response := environment.request(t, http.MethodPost, target, body, headers)
		regenerationIntegrationAssertProjection(t, response, wantStatus)
		capture := upstream.nextCapture(t)
		regenerationIntegrationAssertCapture(t, environment, capture, "Bearer "+token)
		nonces = append(nonces, capture.nonce)
		if index > 0 && nonces[index] == nonces[index-1] {
			t.Error("internal nonce was reused")
		}
	}
	if calls := upstream.calls.Load(); calls != int32(len(wantStatuses)) {
		t.Errorf("internal calls = %d, want %d", calls, len(wantStatuses))
	}
}

func TestRegenerationIntegrationStartPreservesEquivalentOffsetFractionalRevision(t *testing.T) {
	environment, upstream := newRegenerationIntegrationHarness(t,
		regenerationIntegrationResponse{status: http.StatusAccepted, body: validRegenerationProjection},
	)
	token := environment.issueToken(t, false)

	// Give this isolated document a non-zero millisecond fraction so the
	// offset/fractional representation is unambiguous.
	updatedAt := environment.database.Now.Add(-2*time.Hour + 123*time.Millisecond)
	environment.database.Exec(
		`UPDATE "Document" SET "updatedAt" = ? WHERE "id" = 'doc-resume'`,
		regenerationIntegrationTimestamp(updatedAt),
	)
	document, err := environment.database.Store.GetDocument(
		t.Context(),
		"app-sent",
		"profile-1",
		domain.DocumentKindResume,
	)
	if err != nil {
		t.Fatal(err)
	}
	if document.UpdatedAt.UnixMilli() != updatedAt.UnixMilli() {
		t.Fatalf("fixture updatedAt = %s, want millisecond %d", document.UpdatedAt, updatedAt.UnixMilli())
	}

	zone := time.FixedZone("UTC+05:30", 5*60*60+30*60)
	revision := document.UpdatedAt.In(zone).Format("2006-01-02T15:04:05.000-07:00")
	parsedRevision, err := domain.ParseDocumentRevision(revision)
	if err != nil {
		t.Fatalf("offset/fractional revision %q is invalid: %v", revision, err)
	}
	if parsedRevision.UnixMilli() != document.UpdatedAt.UnixMilli() {
		t.Fatalf("revision millisecond = %d, document millisecond = %d", parsedRevision.UnixMilli(), document.UpdatedAt.UnixMilli())
	}
	if revision == document.UpdatedAt.UTC().Format(time.RFC3339Nano) || !strings.Contains(revision, ".123") {
		t.Fatalf("revision = %q, want a distinct offset/fractional representation", revision)
	}

	authorization := "Bearer " + token
	response := environment.request(
		t,
		http.MethodPost,
		regenerationIntegrationStartTarget("app-sent", domain.DocumentKindResume, "profile-1"),
		regenerationIntegrationStartBody("summary", revision),
		regenerationIntegrationPublicHeaders(authorization, regenerationIntegrationIDempotencyKey),
	)
	regenerationIntegrationAssertProjection(t, response, http.StatusAccepted,
		token, auth.HashToken(token), regenerationIntegrationPrivateText)
	if location := response.Header().Get("Location"); location != "/api/mobile/v1/applications/app-sent/documents/RESUME/regenerations/job-1?profileId=profile-1&unitId=summary" {
		t.Errorf("Location = %q", location)
	}
	capture := upstream.nextCapture(t)
	regenerationIntegrationAssertCapture(t, environment, capture, authorization)
	expectedBody := regenerationIntegrationExpectedStartBody(revision)
	if string(capture.body) != expectedBody {
		t.Errorf("internal start body = %s, want original revision in %s", capture.body, expectedBody)
	}
	var payload struct {
		ExpectedDocumentRevision string `json:"expectedDocumentRevision"`
	}
	if err := json.Unmarshal(capture.body, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.ExpectedDocumentRevision != revision {
		t.Errorf("internal expectedDocumentRevision = %q, want original %q", payload.ExpectedDocumentRevision, revision)
	}
	if calls := upstream.calls.Load(); calls != 1 {
		t.Errorf("internal calls = %d, want 1", calls)
	}
}

func TestRegenerationIntegrationStartDenialsMakeNoUpstreamCalls(t *testing.T) {
	tests := []struct {
		name                 string
		applicationID        string
		profileID            string
		kind                 domain.DocumentKind
		unitID               string
		revisionKind         domain.DocumentKind
		revisionOffset       time.Duration
		malformedRevision    bool
		omitIDempotencyKey   bool
		wantStatus           int
		wantCode             string
		wantValidationField  string
		checkCoverUnitAbsent bool
	}{
		{name: "email", kind: domain.DocumentKindEmail, unitID: "subject", revisionKind: domain.DocumentKindEmail, wantStatus: http.StatusBadRequest, wantCode: "validation_error", wantValidationField: "kind"},
		{name: "resume publication", unitID: "publication:1", wantStatus: http.StatusBadRequest, wantCode: "validation_error", wantValidationField: "unitId"},
		{name: "resume certification", unitID: "certification:1", wantStatus: http.StatusBadRequest, wantCode: "validation_error", wantValidationField: "unitId"},
		{name: "resume custom entry", unitID: "custom-entry:1", wantStatus: http.StatusBadRequest, wantCode: "validation_error", wantValidationField: "unitId"},
		{name: "cover sender", kind: domain.DocumentKindCoverLetter, unitID: "sender", revisionKind: domain.DocumentKindCoverLetter, wantStatus: http.StatusBadRequest, wantCode: "validation_error", wantValidationField: "unitId"},
		{name: "cover date", kind: domain.DocumentKindCoverLetter, unitID: "date", revisionKind: domain.DocumentKindCoverLetter, wantStatus: http.StatusBadRequest, wantCode: "validation_error", wantValidationField: "unitId"},
		{name: "cover signature", kind: domain.DocumentKindCoverLetter, unitID: "signature", revisionKind: domain.DocumentKindCoverLetter, wantStatus: http.StatusBadRequest, wantCode: "validation_error", wantValidationField: "unitId"},
		{name: "stale revision", unitID: "summary", revisionOffset: -24 * time.Hour, wantStatus: http.StatusConflict, wantCode: "conflict"},
		{name: "missing persisted unit", unitID: "missing", wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "cross profile", profileID: "profile-2", unitID: "summary", wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "archive", applicationID: "app-archived", unitID: "summary", wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "review", applicationID: "app-review", unitID: "summary", wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "cover recipient is not materialized", kind: domain.DocumentKindCoverLetter, unitID: "recipient", revisionKind: domain.DocumentKindCoverLetter, wantStatus: http.StatusNotFound, wantCode: "not_found", checkCoverUnitAbsent: true},
		{name: "cover greeting is not materialized", kind: domain.DocumentKindCoverLetter, unitID: "greeting", revisionKind: domain.DocumentKindCoverLetter, wantStatus: http.StatusNotFound, wantCode: "not_found", checkCoverUnitAbsent: true},
		{name: "missing idempotency key", unitID: "summary", omitIDempotencyKey: true, wantStatus: http.StatusBadRequest, wantCode: "validation_error", wantValidationField: "idempotencyKey"},
		{name: "malformed revision", unitID: "summary", malformedRevision: true, wantStatus: http.StatusBadRequest, wantCode: "validation_error", wantValidationField: "expectedDocumentRevision"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			environment, upstream := newRegenerationIntegrationHarness(t)
			token := environment.issueToken(t, false)
			applicationID := test.applicationID
			if applicationID == "" {
				applicationID = "app-sent"
			}
			profileID := test.profileID
			if profileID == "" {
				profileID = "profile-1"
			}
			kind := test.kind
			if kind == "" {
				kind = domain.DocumentKindResume
			}
			unitID := test.unitID
			if unitID == "" {
				unitID = "summary"
			}
			revisionKind := test.revisionKind
			if revisionKind == "" {
				revisionKind = domain.DocumentKindResume
			}
			revision := regenerationIntegrationRevision(t, environment, "app-sent", "profile-1", revisionKind)
			if test.revisionOffset != 0 {
				revision = environment.database.Now.Add(test.revisionOffset).UTC().Format(time.RFC3339Nano)
			}
			if test.malformedRevision {
				revision = "yesterday"
			}
			idempotencyKey := regenerationIntegrationIDempotencyKey
			if test.omitIDempotencyKey {
				idempotencyKey = ""
			}
			response := environment.request(
				t,
				http.MethodPost,
				regenerationIntegrationStartTarget(applicationID, kind, profileID),
				regenerationIntegrationStartBody(unitID, revision),
				regenerationIntegrationPublicHeaders("Bearer "+token, idempotencyKey),
			)
			envelope := regenerationIntegrationAssertError(t, response, test.wantStatus, test.wantCode)
			if test.wantValidationField != "" && envelope.Error.Fields[test.wantValidationField] == "" {
				t.Errorf("validation fields = %v, want %q", envelope.Error.Fields, test.wantValidationField)
			}
			regenerationIntegrationAssertNoInternalResponseHeaders(t, response)
			if test.checkCoverUnitAbsent {
				regenerationIntegrationAssertLetterUnitAbsent(t, environment, unitID)
			}
			upstream.requireNoCalls(t)
		})
	}
}

func TestRegenerationIntegrationStatusSuccess(t *testing.T) {
	environment, upstream := newRegenerationIntegrationHarness(t,
		regenerationIntegrationResponse{status: http.StatusOK, body: validRegenerationProjection},
	)
	token := environment.issueToken(t, false)
	tokenID := regenerationIntegrationTokenID(t, environment, token)
	seed := newRegenerationIntegrationStatusSeed(t, environment, "job-1", tokenID)
	seedRegenerationIntegrationJob(t, environment, seed)
	authorization := "Bearer " + token
	response := environment.request(
		t,
		http.MethodGet,
		regenerationIntegrationStatusTarget("app-sent", domain.DocumentKindResume, "job-1", "profile-1", "summary"),
		nil,
		regenerationIntegrationPublicHeaders(authorization, ""),
	)
	regenerationIntegrationAssertProjection(t, response, http.StatusOK,
		token, auth.HashToken(token), seed.request.operation, regenerationIntegrationPrivateText)
	regenerationIntegrationAssertNoInternalResponseHeaders(t, response)
	capture := upstream.nextCapture(t)
	regenerationIntegrationAssertCapture(t, environment, capture, authorization)
	expectedBody := regenerationIntegrationExpectedStatusBody(seed.scope)
	if string(capture.body) != expectedBody {
		t.Errorf("internal status body = %s, want %s", capture.body, expectedBody)
	}
	for _, forbidden := range []string{"expectedDocumentRevision", "idempotencyKey", "tokenId"} {
		if strings.Contains(string(capture.body), forbidden) {
			t.Errorf("internal status body contains %s: %s", forbidden, capture.body)
		}
	}
	if calls := upstream.calls.Load(); calls != 1 {
		t.Errorf("internal calls = %d, want 1", calls)
	}
}

func TestRegenerationIntegrationReadOnlyAndCapabilities(t *testing.T) {
	t.Run("read-only start and session capabilities", func(t *testing.T) {
		environment, upstream := newRegenerationIntegrationHarness(t)
		writable := environment.issueToken(t, false)
		readOnly := environment.issueToken(t, true)
		if !regenerationIntegrationSessionCapability(t, environment, writable) {
			t.Error("ready writable session documents.regenerateUnit = false")
		}
		if regenerationIntegrationSessionCapability(t, environment, readOnly) {
			t.Error("read-only session documents.regenerateUnit = true")
		}
		revision := regenerationIntegrationRevision(t, environment, "app-sent", "profile-1", domain.DocumentKindResume)
		response := environment.request(
			t,
			http.MethodPost,
			regenerationIntegrationStartTarget("app-sent", domain.DocumentKindResume, "profile-1"),
			regenerationIntegrationStartBody("summary", revision),
			regenerationIntegrationPublicHeaders("Bearer "+readOnly, regenerationIntegrationIDempotencyKey),
		)
		regenerationIntegrationAssertError(t, response, http.StatusForbidden, "read_only")
		regenerationIntegrationAssertNoInternalResponseHeaders(t, response)
		upstream.requireNoCalls(t)
	})

	t.Run("writable token becoming read-only retains status read", func(t *testing.T) {
		environment, upstream := newRegenerationIntegrationHarness(t,
			regenerationIntegrationResponse{status: http.StatusOK, body: validRegenerationProjection},
		)
		token := environment.issueToken(t, false)
		tokenID := regenerationIntegrationTokenID(t, environment, token)
		seed := newRegenerationIntegrationStatusSeed(t, environment, "job-1", tokenID)
		seedRegenerationIntegrationJob(t, environment, seed)
		if !regenerationIntegrationSessionCapability(t, environment, token) {
			t.Error("writable session documents.regenerateUnit = false")
		}
		environment.database.Exec(`UPDATE "PersonalToken" SET "readOnly" = ? WHERE "id" = ?`, true, tokenID)
		if regenerationIntegrationSessionCapability(t, environment, token) {
			t.Error("changed read-only session documents.regenerateUnit = true")
		}
		response := environment.request(
			t,
			http.MethodGet,
			regenerationIntegrationStatusTarget("app-sent", domain.DocumentKindResume, "job-1", "profile-1", "summary"),
			nil,
			regenerationIntegrationPublicHeaders("Bearer "+token, ""),
		)
		regenerationIntegrationAssertProjection(t, response, http.StatusOK,
			token, auth.HashToken(token), seed.request.operation, regenerationIntegrationPrivateText)
		capture := upstream.nextCapture(t)
		regenerationIntegrationAssertCapture(t, environment, capture, "Bearer "+token)
		if string(capture.body) != regenerationIntegrationExpectedStatusBody(seed.scope) {
			t.Errorf("internal status body = %s", capture.body)
		}
		if calls := upstream.calls.Load(); calls != 1 {
			t.Errorf("internal calls = %d, want 1", calls)
		}
	})
}

type regenerationIntegrationStatusDenialOptions struct {
	name                 string
	jobID                string
	fixtureApplicationID string
	targetApplicationID  string
	targetProfileID      string
	targetKind           domain.DocumentKind
	targetUnitID         string
	targetJobID          string
	legacy               bool
	wrongOperation       bool
	crossToken           bool
	revoke               bool
	wantStatus           int
	wantCode             string
}

func regenerationIntegrationRunStatusDenial(
	t *testing.T,
	options regenerationIntegrationStatusDenialOptions,
) {
	t.Helper()
	environment, upstream := newRegenerationIntegrationHarness(t)
	token := environment.issueToken(t, false)
	tokenID := regenerationIntegrationTokenID(t, environment, token)
	jobID := options.jobID
	if jobID == "" {
		jobID = "job-denial"
	}
	fixtureApplicationID := options.fixtureApplicationID
	if fixtureApplicationID == "" {
		fixtureApplicationID = "app-sent"
	}
	scope := regenerationIntegrationScope(jobID, fixtureApplicationID, "profile-1", tokenID)
	storedRevision := environment.database.Now.Add(-8 * time.Hour).UTC().Format(time.RFC3339Nano)
	if fixtureApplicationID == "app-sent" {
		storedRevision = regenerationIntegrationRevision(t, environment, "app-sent", "profile-1", domain.DocumentKindResume)
	}
	seed := newRegenerationIntegrationJobSeed(t, environment, scope, storedRevision)
	if options.legacy {
		// Keep the binding row: a browser/legacy job must still be rejected.
		seed.input = regenerationIntegrationJobInputJSON(t, scope, storedRevision, false)
	}
	if options.wrongOperation {
		seed.request.operation = domain.UnitRegenerationJobType + ":" + strings.Repeat("0", 64)
	}
	seedRegenerationIntegrationJob(t, environment, seed)

	requestToken := token
	if options.crossToken {
		otherToken := environment.issueToken(t, false)
		otherTokenID := regenerationIntegrationTokenID(t, environment, otherToken)
		// Even a binding for the other token cannot change the job's stored
		// mobileScope identity.
		seedRegenerationIntegrationBinding(t, environment, regenerationIntegrationBinding{
			key:        "request-" + jobID + "-other-token",
			tokenID:    otherTokenID,
			operation:  seed.request.operation,
			resourceID: jobID,
		})
		requestToken = otherToken
	}
	if options.revoke {
		revoked := environment.request(
			t,
			http.MethodDelete,
			"/api/mobile/v1/session",
			nil,
			regenerationIntegrationPublicHeaders("Bearer "+token, ""),
		)
		if revoked.Code != http.StatusNoContent {
			t.Fatalf("revoke status = %d; body %s", revoked.Code, revoked.Body.String())
		}
	}

	targetApplicationID := options.targetApplicationID
	if targetApplicationID == "" {
		targetApplicationID = fixtureApplicationID
	}
	targetProfileID := options.targetProfileID
	if targetProfileID == "" {
		targetProfileID = "profile-1"
	}
	targetKind := options.targetKind
	if targetKind == "" {
		targetKind = domain.DocumentKindResume
	}
	targetUnitID := options.targetUnitID
	if targetUnitID == "" {
		targetUnitID = "summary"
	}
	targetJobID := options.targetJobID
	if targetJobID == "" {
		targetJobID = jobID
	}
	response := environment.request(
		t,
		http.MethodGet,
		regenerationIntegrationStatusTarget(targetApplicationID, targetKind, targetJobID, targetProfileID, targetUnitID),
		nil,
		regenerationIntegrationPublicHeaders("Bearer "+requestToken, ""),
	)
	wantStatus := options.wantStatus
	if wantStatus == 0 {
		wantStatus = http.StatusNotFound
	}
	wantCode := options.wantCode
	if wantCode == "" {
		wantCode = "not_found"
	}
	regenerationIntegrationAssertError(t, response, wantStatus, wantCode)
	regenerationIntegrationAssertNoInternalResponseHeaders(t, response)
	upstream.requireNoCalls(t)
}

func TestRegenerationIntegrationStatusDenialsMakeNoUpstreamCalls(t *testing.T) {
	tests := []regenerationIntegrationStatusDenialOptions{
		{name: "revoked token", jobID: "job-deny-revoked", revoke: true, wantStatus: http.StatusUnauthorized, wantCode: "unauthorized"},
		{name: "cross profile", jobID: "job-deny-profile", targetProfileID: "profile-2"},
		{name: "cross application", jobID: "job-deny-application", targetApplicationID: "app-other", targetProfileID: "profile-2", targetUnitID: "secret"},
		{name: "archive", jobID: "job-deny-archive", fixtureApplicationID: "app-archived"},
		{name: "review", jobID: "job-deny-review", fixtureApplicationID: "app-review"},
		{name: "kind", jobID: "job-deny-kind", targetKind: domain.DocumentKindCoverLetter},
		{name: "unit", jobID: "job-deny-unit", targetUnitID: "experience:1"},
		{name: "job", jobID: "job-deny-job", targetJobID: "job-missing"},
		{name: "cross token", jobID: "job-deny-token", crossToken: true},
		{name: "legacy browser mobileScope absent with binding", jobID: "job-deny-legacy", legacy: true},
		{name: "wrong MobileRequest operation", jobID: "job-deny-operation", wrongOperation: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			regenerationIntegrationRunStatusDenial(t, test)
		})
	}
}

func TestRegenerationIntegrationInternalFailuresAreSafe(t *testing.T) {
	unknownFieldProjection := strings.Replace(
		validRegenerationProjection,
		`"outcome":"rewritten"`,
		`"outcome":"rewritten","input":{"from":"Current summary"}`,
		1,
	)
	tests := []struct {
		name     string
		response regenerationIntegrationResponse
	}{
		{
			name: "internal 500",
			response: regenerationIntegrationResponse{
				status:   http.StatusInternalServerError,
				body:     `{"error":"provider secret","input":{"from":"Current summary"},"tokenId":"token-secret"}`,
				replayed: true,
			},
		},
		{
			name: "strict unknown projection field",
			response: regenerationIntegrationResponse{
				status:   http.StatusAccepted,
				body:     unknownFieldProjection,
				replayed: true,
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			environment, upstream := newRegenerationIntegrationHarness(t, test.response)
			token := environment.issueToken(t, false)
			revision := regenerationIntegrationRevision(t, environment, "app-sent", "profile-1", domain.DocumentKindResume)
			authorization := "Bearer " + token
			response := environment.request(
				t,
				http.MethodPost,
				regenerationIntegrationStartTarget("app-sent", domain.DocumentKindResume, "profile-1"),
				regenerationIntegrationStartBody("summary", revision),
				regenerationIntegrationPublicHeaders(authorization, regenerationIntegrationIDempotencyKey),
			)
			envelope := regenerationIntegrationAssertError(t, response, http.StatusBadGateway, "backend_unavailable")
			if envelope.Error.Message != "The regeneration service is unavailable. Try again later." {
				t.Errorf("backend error message = %q", envelope.Error.Message)
			}
			var raw struct {
				Error map[string]json.RawMessage `json:"error"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &raw); err != nil {
				t.Fatal(err)
			}
			if len(raw.Error) != 2 || raw.Error["code"] == nil || raw.Error["message"] == nil {
				t.Errorf("backend error contains extra internal fields: %s", response.Body.String())
			}
			for _, secret := range []string{
				"provider secret",
				"token-secret",
				regenerationIntegrationPrivateText,
				token,
				auth.HashToken(token),
				auth.MobileInternalPath,
				upstream.server.URL,
			} {
				if strings.Contains(response.Body.String(), secret) {
					t.Errorf("backend error leaked %q: %s", secret, response.Body.String())
				}
			}
			regenerationIntegrationAssertNoInternalResponseHeaders(t, response)
			capture := upstream.nextCapture(t)
			regenerationIntegrationAssertCapture(t, environment, capture, authorization)
			if string(capture.body) != regenerationIntegrationExpectedStartBody(revision) {
				t.Errorf("internal start body = %s", capture.body)
			}
			if calls := upstream.calls.Load(); calls != 1 {
				t.Errorf("internal calls = %d, want 1", calls)
			}
		})
	}
}
