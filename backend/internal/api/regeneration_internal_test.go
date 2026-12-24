package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const (
	regenerationTestSecret   = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	regenerationTestPassword = "argon2id:m=19456,t=2,p=1:AAAAAAAAAAAAAAAAAAAAAA:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
)

const validRegenerationProjection = `{
	"jobId":"job-1",
	"status":"DONE",
	"step":null,
	"error":null,
	"jobRevision":"2026-12-19T13:00:00.123456789+01:00",
	"retryable":false,
	"outcomeUnknown":false,
	"documentRevision":"2026-12-19T12:00:00Z",
	"currentLatestVersion":{"id":"ver-1","createdAt":"2026-12-19T07:00:00-05:00"},
	"outcome":"rewritten"
}`

type capturedRegenerationRequest struct {
	method        string
	path          string
	rawQuery      string
	contentType   string
	authorization string
	cookie        string
	timestamp     string
	nonce         string
	signature     string
	body          []byte
}

func regenerationAuthenticator(t *testing.T) *auth.Authenticator {
	t.Helper()
	authenticator, err := auth.New(regenerationTestSecret, regenerationTestPassword)
	if err != nil {
		t.Fatal(err)
	}
	return authenticator
}

func TestCallRegenerationInternalContract(t *testing.T) {
	t.Parallel()
	fixed := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name           string
		payload        any
		wantBody       string
		wantHTTPStatus int
	}{
		{
			name: "start",
			payload: regenerationInternalStart{
				Operation:                regenerationOperationStart,
				ProfileID:                "profile-1",
				ApplicationID:            "app-1",
				Kind:                     domain.DocumentKindResume,
				UnitID:                   "summary",
				ExpectedDocumentRevision: "2026-12-19T12:00:00Z",
				IdempotencyKey:           "0123456789abcdef",
			},
			wantBody:       `{"operation":"start","profileId":"profile-1","applicationId":"app-1","kind":"RESUME","unitId":"summary","expectedDocumentRevision":"2026-12-19T12:00:00Z","idempotencyKey":"0123456789abcdef"}`,
			wantHTTPStatus: http.StatusAccepted,
		},
		{
			name: "status uses POST and omits start-only fields",
			payload: regenerationInternalStatus{
				Operation:     regenerationOperationStatus,
				ProfileID:     "profile-1",
				ApplicationID: "app-1",
				Kind:          domain.DocumentKindCoverLetter,
				UnitID:        "paragraph:1",
				JobID:         "job-1",
			},
			wantBody:       `{"operation":"status","profileId":"profile-1","applicationId":"app-1","kind":"COVER_LETTER","unitId":"paragraph:1","jobId":"job-1"}`,
			wantHTTPStatus: http.StatusOK,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			authenticator := regenerationAuthenticator(t)
			captured := make(chan capturedRegenerationRequest, 1)
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				body, err := io.ReadAll(io.LimitReader(request.Body, maxRegenerationResponseBytes+1))
				if err != nil {
					writer.WriteHeader(http.StatusBadRequest)
					return
				}
				capture := capturedRegenerationRequest{
					method:        request.Method,
					path:          request.URL.Path,
					rawQuery:      request.URL.RawQuery,
					contentType:   request.Header.Get("Content-Type"),
					authorization: request.Header.Get("Authorization"),
					cookie:        request.Header.Get("Cookie"),
					timestamp:     request.Header.Get("X-Dossier-Internal-Timestamp"),
					nonce:         request.Header.Get("X-Dossier-Internal-Nonce"),
					signature:     request.Header.Get("X-Dossier-Internal-Signature"),
					body:          body,
				}
				captured <- capture
				timestamp, err := strconv.ParseInt(capture.timestamp, 10, 64)
				if err != nil {
					writer.WriteHeader(http.StatusUnauthorized)
					return
				}
				signed := auth.MobileInternalRequest{
					Method:        request.Method,
					Path:          request.URL.Path,
					Timestamp:     timestamp,
					Nonce:         capture.nonce,
					Authorization: capture.authorization,
					Body:          body,
				}
				if err := authenticator.VerifyMobileInternalRequest(signed, capture.signature, fixed); err != nil {
					writer.WriteHeader(http.StatusUnauthorized)
					return
				}
				writer.Header().Set("Location", auth.MobileInternalPath+"?jobId=internal-only")
				writer.Header().Set("Idempotency-Replayed", "true")
				writer.WriteHeader(test.wantHTTPStatus)
				_, _ = io.WriteString(writer, validRegenerationProjection)
			}))
			defer upstream.Close()
			server := &Server{
				auth:           authenticator,
				config:         config.Config{NextInternalURL: upstream.URL},
				now:            func() time.Time { return fixed },
				internalClient: upstream.Client(),
			}
			const authorization = "BeArEr dossier_pat_exact-credential"
			result, err := server.callRegenerationInternal(t.Context(), authorization, test.payload)
			if err != nil {
				t.Fatal(err)
			}
			capture := <-captured
			if capture.method != http.MethodPost || capture.path != auth.MobileInternalPath || capture.rawQuery != "" {
				t.Errorf("internal request line = %s %s?%s", capture.method, capture.path, capture.rawQuery)
			}
			if capture.contentType != "application/json" {
				t.Errorf("Content-Type = %q", capture.contentType)
			}
			if capture.authorization != authorization {
				t.Errorf("Authorization changed to %q", capture.authorization)
			}
			if capture.cookie != "" {
				t.Error("public cookie reached internal upstream")
			}
			if capture.timestamp != strconv.FormatInt(fixed.Unix(), 10) {
				t.Errorf("timestamp = %q", capture.timestamp)
			}
			if len(capture.nonce) != 24 || len(capture.signature) != 43 {
				t.Errorf("nonce/signature lengths = %d/%d", len(capture.nonce), len(capture.signature))
			}
			if string(capture.body) != test.wantBody {
				t.Errorf("raw body = %s, want %s", capture.body, test.wantBody)
			}
			if result.status != test.wantHTTPStatus || !result.replayed {
				t.Errorf("result status/replayed = %d/%v", result.status, result.replayed)
			}
			if result.projection.JobRevision != regenerationTimestamp("2026-12-19T12:00:00.123456789Z") {
				t.Errorf("jobRevision = %q", result.projection.JobRevision)
			}
			if result.projection.CurrentLatestVersion == nil || result.projection.CurrentLatestVersion.CreatedAt != regenerationTimestamp("2026-12-19T12:00:00Z") {
				t.Errorf("currentLatestVersion = %+v", result.projection.CurrentLatestVersion)
			}
			encoded, err := json.Marshal(result.projection)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(encoded, &fields); err != nil {
				t.Fatal(err)
			}
			if len(fields) != 10 {
				t.Errorf("public projection has %d fields: %s", len(fields), encoded)
			}
			for _, forbidden := range []string{"input", "from", "result", "unit", "text", "tokenId", "hash", "previous"} {
				if _, present := fields[forbidden]; present {
					t.Errorf("public projection relayed %q: %s", forbidden, encoded)
				}
			}
		})
	}
}

func TestCallRegenerationInternalUsesFreshNonceAndClock(t *testing.T) {
	t.Parallel()
	authenticator := regenerationAuthenticator(t)
	fixed := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	nonces := make(chan string, 2)
	timestamps := make(chan string, 2)
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		nonces <- request.Header.Get("X-Dossier-Internal-Nonce")
		timestamps <- request.Header.Get("X-Dossier-Internal-Timestamp")
		writer.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(writer, validRegenerationProjection)
	}))
	defer upstream.Close()
	clockCalls := 0
	server := &Server{
		auth:   authenticator,
		config: config.Config{NextInternalURL: upstream.URL},
		now: func() time.Time {
			clockCalls++
			return fixed.Add(time.Duration(clockCalls) * time.Second)
		},
		internalClient: upstream.Client(),
	}
	payload := regenerationInternalStatus{
		Operation:     regenerationOperationStatus,
		ProfileID:     "profile-1",
		ApplicationID: "app-1",
		Kind:          domain.DocumentKindResume,
		UnitID:        "summary",
		JobID:         "job-1",
	}
	for range 2 {
		if _, err := server.callRegenerationInternal(t.Context(), "Bearer credential", payload); err != nil {
			t.Fatal(err)
		}
	}
	firstNonce, secondNonce := <-nonces, <-nonces
	firstTimestamp, secondTimestamp := <-timestamps, <-timestamps
	if firstNonce == secondNonce {
		t.Error("internal nonce was reused")
	}
	if firstTimestamp == secondTimestamp || clockCalls != 2 {
		t.Errorf("timestamps = %q, %q; clock calls = %d", firstTimestamp, secondTimestamp, clockCalls)
	}
}

func TestCallRegenerationInternalRejectsInvalidProjection(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		body string
	}{
		{name: "unknown top-level field", body: `{"jobId":"job-1","status":"DONE","step":null,"error":null,"jobRevision":"2026-12-19T12:00:00Z","retryable":false,"outcomeUnknown":false,"documentRevision":"2026-12-19T12:00:00Z","currentLatestVersion":null,"outcome":null,"input":{"from":"secret"}}`},
		{name: "unknown nested field", body: `{"jobId":"job-1","status":"DONE","step":null,"error":null,"jobRevision":"2026-12-19T12:00:00Z","retryable":false,"outcomeUnknown":false,"documentRevision":"2026-12-19T12:00:00Z","currentLatestVersion":{"id":"ver-1","createdAt":"2026-12-19T12:00:00Z","text":"secret"},"outcome":null}`},
		{name: "manual retry", body: `{"jobId":"job-1","status":"FAILED","step":null,"error":null,"jobRevision":"2026-12-19T12:00:00Z","retryable":true,"outcomeUnknown":false,"documentRevision":"2026-12-19T12:00:00Z","currentLatestVersion":null,"outcome":null}`},
		{name: "missing retryable", body: strings.Replace(validRegenerationProjection, `"retryable":false,`, "", 1)},
		{name: "null retryable", body: strings.Replace(validRegenerationProjection, `"retryable":false`, `"retryable":null`, 1)},
		{name: "missing outcomeUnknown", body: strings.Replace(validRegenerationProjection, `"outcomeUnknown":false,`, "", 1)},
		{name: "null outcomeUnknown", body: strings.Replace(validRegenerationProjection, `"outcomeUnknown":false`, `"outcomeUnknown":null`, 1)},
		{name: "invalid timestamp", body: `{"jobId":"job-1","status":"DONE","step":null,"error":null,"jobRevision":"yesterday","retryable":false,"outcomeUnknown":false,"documentRevision":"2026-12-19T12:00:00Z","currentLatestVersion":null,"outcome":null}`},
		{name: "invalid UTF-8", body: strings.Replace(validRegenerationProjection, `"step":null`, `"step":"`+string([]byte{0xff})+`"`, 1)},
		{name: "DONE without outcome", body: strings.Replace(validRegenerationProjection, `"outcome":"rewritten"`, `"outcome":null`, 1)},
		{name: "QUEUED with outcome", body: strings.Replace(validRegenerationProjection, `"status":"DONE"`, `"status":"QUEUED"`, 1)},
		{name: "missing step", body: strings.Replace(validRegenerationProjection, `"step":null,`, "", 1)},
		{name: "missing error", body: strings.Replace(validRegenerationProjection, `"error":null,`, "", 1)},
		{name: "missing currentLatestVersion", body: strings.Replace(validRegenerationProjection, `"currentLatestVersion":{"id":"ver-1","createdAt":"2026-12-19T07:00:00-05:00"},`, "", 1)},
		{name: "missing outcome", body: strings.Replace(validRegenerationProjection, ",\n\t\"outcome\":\"rewritten\"", "", 1)},
		{name: "multiple JSON values", body: validRegenerationProjection + `{}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(writer, test.body)
			}))
			defer upstream.Close()
			server := &Server{
				auth:           regenerationAuthenticator(t),
				config:         config.Config{NextInternalURL: upstream.URL},
				now:            time.Now,
				internalClient: upstream.Client(),
			}
			_, err := server.callRegenerationInternal(t.Context(), "Bearer credential", regenerationInternalStatus{})
			if !errors.Is(err, errRegenerationUnavailable) {
				t.Fatalf("error = %v, want backend unavailable", err)
			}
		})
	}
}

func TestCallRegenerationInternalTransportBoundaries(t *testing.T) {
	t.Parallel()
	t.Run("redirect is not followed", func(t *testing.T) {
		t.Parallel()
		var redirectedCalls atomic.Int32
		redirectTarget := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			redirectedCalls.Add(1)
			writer.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(writer, validRegenerationProjection)
		}))
		defer redirectTarget.Close()
		upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			writer.Header().Set("Location", redirectTarget.URL)
			writer.WriteHeader(http.StatusTemporaryRedirect)
		}))
		defer upstream.Close()
		server := &Server{
			auth:           regenerationAuthenticator(t),
			config:         config.Config{NextInternalURL: upstream.URL},
			now:            time.Now,
			internalClient: newRegenerationHTTPClient(),
		}
		_, err := server.callRegenerationInternal(t.Context(), "Bearer credential", regenerationInternalStatus{})
		if !errors.Is(err, errRegenerationUnavailable) || redirectedCalls.Load() != 0 {
			t.Fatalf("error = %v; redirect calls = %d", err, redirectedCalls.Load())
		}
	})
	t.Run("response size limit", func(t *testing.T) {
		t.Parallel()
		for _, test := range []struct {
			name      string
			extraByte int
			wantError bool
		}{
			{name: "exactly 64 KiB", extraByte: 0},
			{name: "64 KiB plus one", extraByte: 1, wantError: true},
		} {
			t.Run(test.name, func(t *testing.T) {
				t.Parallel()
				upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
					padding := maxRegenerationResponseBytes - len(validRegenerationProjection) + test.extraByte
					writer.WriteHeader(http.StatusOK)
					_, _ = io.WriteString(writer, validRegenerationProjection+strings.Repeat(" ", padding))
				}))
				defer upstream.Close()
				server := &Server{
					auth:           regenerationAuthenticator(t),
					config:         config.Config{NextInternalURL: upstream.URL},
					now:            time.Now,
					internalClient: upstream.Client(),
				}
				_, err := server.callRegenerationInternal(t.Context(), "Bearer credential", regenerationInternalStatus{})
				if test.wantError && !errors.Is(err, errRegenerationUnavailable) {
					t.Fatalf("error = %v, want response-size failure", err)
				}
				if !test.wantError && err != nil {
					t.Fatal(err)
				}
			})
		}
	})
	t.Run("network and server failures", func(t *testing.T) {
		t.Parallel()
		for _, status := range []int{http.StatusInternalServerError, http.StatusBadGateway} {
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
				writer.WriteHeader(status)
				_, _ = io.WriteString(writer, `{"error":"provider secret"}`)
			}))
			server := &Server{
				auth:           regenerationAuthenticator(t),
				config:         config.Config{NextInternalURL: upstream.URL},
				now:            time.Now,
				internalClient: upstream.Client(),
			}
			_, err := server.callRegenerationInternal(t.Context(), "Bearer credential", regenerationInternalStatus{})
			upstream.Close()
			if !errors.Is(err, errRegenerationUnavailable) {
				t.Errorf("status %d error = %v", status, err)
			}
		}
		upstream := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
		endpoint := upstream.URL
		upstream.Close()
		server := &Server{
			auth:           regenerationAuthenticator(t),
			config:         config.Config{NextInternalURL: endpoint},
			now:            time.Now,
			internalClient: newRegenerationHTTPClient(),
		}
		_, err := server.callRegenerationInternal(t.Context(), "Bearer credential", regenerationInternalStatus{})
		if !errors.Is(err, errRegenerationUnavailable) {
			t.Errorf("network error = %v", err)
		}
	})
}

func TestNewRegenerationHTTPClientBounds(t *testing.T) {
	t.Parallel()
	client := newRegenerationHTTPClient()
	if client.Timeout != 15*time.Second {
		t.Fatalf("client timeout = %v", client.Timeout)
	}
	if client.CheckRedirect == nil {
		t.Fatal("client redirect policy is nil")
	}
	transport, ok := client.Transport.(*http.Transport)
	if !ok || transport.Proxy != nil {
		t.Error("internal client may send credentials through an environment proxy")
	}
}

func TestRegenerationTimestampRejectsNonString(t *testing.T) {
	t.Parallel()
	var timestamp regenerationTimestamp
	if err := json.NewDecoder(bytes.NewBufferString(`123`)).Decode(&timestamp); !errors.Is(err, errInvalidRegenerationProjection) {
		t.Fatalf("error = %v", err)
	}
}
