package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type regenerationDisabledStore struct {
	Store
	calls atomic.Int32
}

func (s *regenerationDisabledStore) VerifyPersonalToken(
	_ context.Context,
	_, _ string,
	_ time.Time,
) (domain.Identity, error) {
	s.calls.Add(1)
	return domain.Identity{ID: "token-1"}, nil
}

func (s *regenerationDisabledStore) GetDocument(
	_ context.Context,
	_, _ string,
	_ domain.DocumentKind,
) (domain.Document, error) {
	s.calls.Add(1)
	return domain.Document{}, errors.New("unexpected document call")
}

func (s *regenerationDisabledStore) VerifyUnitRegeneration(
	_ context.Context,
	_ domain.UnitRegenerationScope,
) error {
	s.calls.Add(1)
	return nil
}

type regenerationRoundTripFunc func(*http.Request) (*http.Response, error)

func (f regenerationRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestRegenerationDisabledGateMakesNoStoreOrInternalCalls(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		enabled     bool
		internalURL string
		requireTLS  bool
	}{
		{name: "default disabled"},
		{name: "disabled with URL", internalURL: "https://next.example.com"},
		{name: "enabled without URL", enabled: true},
		{name: "disabled before transport enforcement", requireTLS: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodPut} {
				t.Run(method, func(t *testing.T) {
					store := &regenerationDisabledStore{}
					var logs bytes.Buffer
					server, err := New(
						store,
						regenerationAuthenticator(t),
						config.Config{
							Version:               "test",
							RequireTLS:            test.requireTLS,
							GoRegenerationEnabled: test.enabled,
							GoDocumentWrites:      test.enabled,
							GoDocumentAI:          test.enabled,
							PDFRead:               test.enabled,
							GmailRead:             test.enabled,
							GmailDrafts:           test.enabled,
							GmailReply:            test.enabled,
							CalendarRead:          test.enabled,
							CalendarCreate:        test.enabled,
							CalendarChange:        test.enabled,
							NextInternalURL:       test.internalURL,
						},
						slog.New(slog.NewTextHandler(&logs, nil)),
					)
					if err != nil {
						t.Fatal(err)
					}
					var internalCalls atomic.Int32
					server.internalClient = &http.Client{Transport: regenerationRoundTripFunc(func(_ *http.Request) (*http.Response, error) {
						internalCalls.Add(1)
						return nil, errors.New("unexpected internal call")
					})}
					target := "/api/mobile/v1/applications/app-1/documents/RESUME/regenerations?profileId=profile-1&unitId=summary"
					body := `{"unitId":"summary","expectedDocumentRevision":"2026-12-19T12:00:00Z"}`
					if method == http.MethodGet {
						target = "/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job-1?profileId=profile-1&unitId=summary"
						body = ""
					}
					requestTarget := target
					if test.requireTLS {
						requestTarget = "http://dossier.example" + target
					}
					request := httptest.NewRequest(method, requestTarget, strings.NewReader(body))
					request.Header.Set("Content-Type", "application/json")
					request.Header.Set("Authorization", "Bearer dossier_pat_"+strings.Repeat("a", 43))
					request.Header.Set("Idempotency-Key", "0123456789abcdef")
					request.Header.Set("Cookie", "public-cookie=secret")
					response := httptest.NewRecorder()
					server.ServeHTTP(response, request)
					if response.Code != http.StatusNotFound {
						t.Fatalf("status = %d; body %s", response.Code, response.Body.String())
					}
					change := httptest.NewRequest(method, "/api/mobile/v1/applications/app-1/documents/RESUME/changes", nil)
					disabled := httptest.NewRecorder()
					server.ServeHTTP(disabled, change)
					if disabled.Code != http.StatusNotFound {
						t.Fatalf("disabled document change status = %d", disabled.Code)
					}
					for _, path := range []string{"gmail", "gmail/draft", "gmail/reply", "gmail/reply/" + strings.Repeat("a", 64), "calendar", "calendar/schedule", "calendar/change", "documents/RESUME/pdf", "documents/RESUME/ai", "documents/RESUME/ai/job-1"} {
						req := httptest.NewRequest(method, "/api/mobile/v1/applications/app-1/"+path, nil)
						req.Header.Set("Authorization", request.Header.Get("Authorization"))
						res := httptest.NewRecorder()
						server.ServeHTTP(res, req)
						if res.Code != http.StatusNotFound {
							t.Errorf("disabled %s returned %d", path, res.Code)
						}
					}
					if store.calls.Load() != 0 || internalCalls.Load() != 0 {
						t.Fatalf("store/internal calls = %d/%d", store.calls.Load(), internalCalls.Load())
					}
					if strings.Contains(logs.String(), "dossier_pat_") || strings.Contains(logs.String(), "public-cookie") {
						t.Fatalf("credential logged: %s", logs.String())
					}
				})
			}
		})
	}
}

func TestIsRegenerationRequest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		target string
		want   bool
	}{
		{name: "start", target: "/api/mobile/v1/applications/app-1/documents/RESUME/regenerations", want: true},
		{name: "status", target: "/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job-1", want: true},
		{name: "encoded job segment", target: "/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job%2F1", want: true},
		{name: "encoded unreserved prefix", target: "/%61pi/mobile/v1/applications/app-1/documents/RESUME/regenerations", want: true},
		{name: "encoded fixed segments", target: "/api/mobile/v1/applications/app-1/%64ocuments/RESUME/%72egenerations", want: true},
		{name: "trailing slash", target: "/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/", want: true},
		{name: "manual retry is not a regeneration route", target: "/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job-1/retry"},
		{name: "document version", target: "/api/mobile/v1/applications/app-1/documents/RESUME/versions/ver-1"},
		{name: "missing kind", target: "/api/mobile/v1/applications/app-1/documents//regenerations"},
		{name: "unrelated prefix", target: "/api/other/v1/applications/app-1/documents/RESUME/regenerations"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			request := httptest.NewRequest(http.MethodPost, test.target, nil)
			if got := isRegenerationRequest(request); got != test.want {
				t.Errorf("isRegenerationRequest() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestEnabledRegenerationStillRequiresTLS(t *testing.T) {
	t.Parallel()
	store := &regenerationDisabledStore{}
	server, err := New(
		store,
		regenerationAuthenticator(t),
		config.Config{
			Version:               "test",
			RequireTLS:            true,
			GoRegenerationEnabled: true,
			NextInternalURL:       "https://next.example.com",
		},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(
		http.MethodPost,
		"http://dossier.example/api/mobile/v1/applications/app-1/documents/RESUME/regenerations?profileId=profile-1",
		strings.NewReader(`{"unitId":"summary","expectedDocumentRevision":"2026-12-19T12:00:00Z"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	var envelope errorResponse
	if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusBadRequest || envelope.Error.Code != "insecure_transport" {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
	if store.calls.Load() != 0 {
		t.Fatalf("store calls = %d", store.calls.Load())
	}
}

func TestNewValidatesNextInternalURLWhileDisabled(t *testing.T) {
	t.Parallel()
	_, err := New(
		&regenerationDisabledStore{},
		regenerationAuthenticator(t),
		config.Config{Version: "test", NextInternalURL: "http://next.example.com"},
		slog.New(slog.NewTextHandler(io.Discard, nil)),
	)
	if err == nil {
		t.Fatal("New() accepted a remote plain-HTTP internal URL while disabled")
	}
}

func TestRegenerationCapability(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		enabled     bool
		internalURL string
		readOnly    bool
		want        bool
	}{
		{name: "default false"},
		{name: "enabled without URL", enabled: true},
		{name: "disabled with URL", internalURL: "https://next.example.com"},
		{name: "ready writable", enabled: true, internalURL: "https://next.example.com", want: true},
		{name: "ready read only", enabled: true, internalURL: "https://next.example.com", readOnly: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			server := &Server{config: config.Config{
				GoRegenerationEnabled: test.enabled,
				NextInternalURL:       test.internalURL,
			}}
			allowed := server.capabilities(domain.Identity{ReadOnly: test.readOnly})
			if allowed["documents.regenerateUnit"] != test.want {
				t.Errorf("documents.regenerateUnit = %v, want %v", allowed["documents.regenerateUnit"], test.want)
			}
			if allowed["documents.change"] {
				t.Fatal("regeneration enabled manual edits")
			}
			server.config.GoRegenerationEnabled = false
			server.config.GoDocumentWrites = test.enabled
			allowed = server.capabilities(domain.Identity{ReadOnly: test.readOnly})
			if allowed["documents.change"] != test.want || allowed["documents.regenerateUnit"] {
				t.Fatal("incorrect independent write capabilities")
			}
		})
	}
}

func TestRegenerationUnitEligible(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		kind   domain.DocumentKind
		unitID string
		want   bool
	}{
		{name: "resume summary", kind: domain.DocumentKindResume, unitID: "summary", want: true},
		{name: "resume experience", kind: domain.DocumentKindResume, unitID: "experience:1", want: true},
		{name: "publication", kind: domain.DocumentKindResume, unitID: "publication:1"},
		{name: "certification", kind: domain.DocumentKindResume, unitID: "certification:1"},
		{name: "custom entry", kind: domain.DocumentKindResume, unitID: "custom-entry:1"},
		{name: "custom line", kind: domain.DocumentKindResume, unitID: "custom-line:1"},
		{name: "custom inline", kind: domain.DocumentKindResume, unitID: "custom-inline:1"},
		{name: "letter paragraph", kind: domain.DocumentKindCoverLetter, unitID: "paragraph:1", want: true},
		{name: "letter sign off", kind: domain.DocumentKindCoverLetter, unitID: "sign-off", want: true},
		{name: "written recipient", kind: domain.DocumentKindCoverLetter, unitID: "recipient", want: true},
		{name: "written greeting", kind: domain.DocumentKindCoverLetter, unitID: "greeting", want: true},
		{name: "sender", kind: domain.DocumentKindCoverLetter, unitID: "sender"},
		{name: "date", kind: domain.DocumentKindCoverLetter, unitID: "date"},
		{name: "signature", kind: domain.DocumentKindCoverLetter, unitID: "signature"},
		{name: "email", kind: domain.DocumentKindEmail, unitID: "body"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := regenerationUnitEligible(test.kind, test.unitID); got != test.want {
				t.Errorf("regenerationUnitEligible() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestPersistedRegenerationUnitDoesNotMaterializeFrame(t *testing.T) {
	t.Parallel()
	trimmedUnit := domain.DocumentUnit{ID: "recipient", Label: "Recipient", Text: "Rendered only"}
	document := domain.Document{
		Units: []domain.DocumentUnit{},
		Trimmed: []domain.TrimmedEntry{
			{Kind: "unit", Unit: &trimmedUnit},
		},
	}
	if persistedRegenerationUnit(document, "recipient") {
		t.Error("trimmed/rendered frame unit was treated as persisted")
	}
	document.Units = append(document.Units, trimmedUnit)
	if !persistedRegenerationUnit(document, "recipient") {
		t.Error("persisted frame unit was rejected")
	}
}

func TestPublicRegenerationLocation(t *testing.T) {
	t.Parallel()
	location := publicRegenerationLocation(regenerationPublicScope{
		applicationID: "app-1",
		profileID:     "profile-1",
		kind:          domain.DocumentKindCoverLetter,
		unitID:        "paragraph:1 & <x>",
	}, "job-1")
	want := "/api/mobile/v1/applications/app-1/documents/COVER_LETTER/regenerations/job-1?profileId=profile-1&unitId=paragraph%3A1+%26+%3Cx%3E"
	if location != want {
		t.Errorf("Location = %q, want %q", location, want)
	}
	if strings.Contains(location, "/api/internal/") {
		t.Error("internal Location leaked")
	}
}

func TestWriteRegenerationInternalError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{name: "invalid", err: &regenerationInternalStatusError{status: http.StatusBadRequest}, wantStatus: http.StatusBadRequest, wantCode: "validation_error"},
		{name: "unauthorized", err: &regenerationInternalStatusError{status: http.StatusUnauthorized}, wantStatus: http.StatusUnauthorized, wantCode: "unauthorized"},
		{name: "read only", err: &regenerationInternalStatusError{status: http.StatusForbidden}, wantStatus: http.StatusForbidden, wantCode: "read_only"},
		{name: "not found", err: &regenerationInternalStatusError{status: http.StatusNotFound}, wantStatus: http.StatusNotFound, wantCode: "not_found"},
		{name: "conflict", err: &regenerationInternalStatusError{status: http.StatusConflict}, wantStatus: http.StatusConflict, wantCode: "conflict"},
		{name: "expired", err: &regenerationInternalStatusError{status: http.StatusGone}, wantStatus: http.StatusGone, wantCode: "regeneration_expired"},
		{name: "network", err: errRegenerationUnavailable, wantStatus: http.StatusBadGateway, wantCode: "backend_unavailable"},
		{name: "unexpected details are hidden", err: errors.New("provider secret and unit text"), wantStatus: http.StatusBadGateway, wantCode: "backend_unavailable"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			var logs bytes.Buffer
			server := &Server{logger: slog.New(slog.NewTextHandler(&logs, nil))}
			request := httptest.NewRequest(http.MethodPost, "/api/mobile/v1/applications/app-1/documents/RESUME/regenerations", nil)
			response := httptest.NewRecorder()
			server.writeRegenerationInternalError(response, request, test.err)
			if response.Code != test.wantStatus {
				t.Errorf("status = %d, want %d", response.Code, test.wantStatus)
			}
			var envelope errorResponse
			if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			if envelope.Error.Code != test.wantCode {
				t.Errorf("code = %q, want %q", envelope.Error.Code, test.wantCode)
			}
			combined := response.Body.String() + logs.String()
			if strings.Contains(combined, "provider secret") || strings.Contains(combined, "unit text") {
				t.Errorf("internal details leaked: %s", combined)
			}
		})
	}
}

func TestRegenerationUnitIDValidation(t *testing.T) {
	t.Parallel()
	for _, value := range []string{
		strings.Repeat("x", 200),
		strings.Repeat("é", 200),
		strings.Repeat("😀", 100),
	} {
		if !validRegenerationUnitID(value) {
			t.Errorf("200-unit ID rejected: %q", value)
		}
	}
	for _, value := range []string{
		"",
		strings.Repeat("x", 201),
		strings.Repeat("😀", 101),
		string([]byte{0xff}),
	} {
		if validRegenerationUnitID(value) {
			t.Errorf("invalid unit ID accepted: %q", value)
		}
	}
}

func TestRegenerationErrorResponseHasNoInternalBody(t *testing.T) {
	t.Parallel()
	server := &Server{logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	request := httptest.NewRequest(http.MethodGet, "/api/mobile/v1/applications/app-1/documents/RESUME/regenerations/job-1", nil)
	response := httptest.NewRecorder()
	server.writeRegenerationInternalError(response, request, &regenerationInternalStatusError{status: http.StatusInternalServerError})
	if response.Code != http.StatusBadGateway || strings.Contains(response.Body.String(), "Internal Server Error") {
		t.Fatalf("response = %d %s", response.Code, response.Body.String())
	}
}
