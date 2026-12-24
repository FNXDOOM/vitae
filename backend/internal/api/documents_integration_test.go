//go:build integration

package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestDocumentHTTPContract(t *testing.T) {
	t.Parallel()
	environment := newTestAPI(t)
	environment.database.SeedDocuments()
	token := environment.issueToken(t, false)

	listed := environment.request(t, http.MethodGet, "/api/mobile/v1/applications/app-sent/documents?profileId=profile-1", nil, bearer(token))
	if listed.Code != http.StatusOK {
		t.Fatalf("list documents = %d; %s", listed.Code, listed.Body.String())
	}
	list := decodeBody[documentListResponse](t, listed)
	if len(list.Items) != 3 || list.Items[0].ID != "doc-resume" || list.Items[1].ID != "doc-letter" || list.Items[2].ID != "doc-email" || list.Items[0].VersionCount != 2 || list.Items[0].TrimmedCount != 2 {
		t.Fatalf("document list = %+v", list)
	}
	if list.Items[0].Revision != list.Items[0].UpdatedAt.Format("2006-01-02T15:04:05.999999999Z07:00") {
		t.Errorf("document revision = %q, updatedAt %s", list.Items[0].Revision, list.Items[0].UpdatedAt)
	}
	var listRaw struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &listRaw); err != nil {
		t.Fatal(err)
	}
	if _, exists := listRaw.Items[0]["units"]; exists {
		t.Error("document list leaked units")
	}

	detailResponse := environment.request(t, http.MethodGet, "/api/mobile/v1/applications/app-sent/documents/RESUME?profileId=profile-1", nil, bearer(token))
	detail := decodeBody[documentDetailResponse](t, detailResponse)
	if detailResponse.Code != http.StatusOK || len(detail.Units) != 2 || len(detail.Trimmed) != 2 || detailResponse.Header().Get("ETag") != `"`+detail.Revision+`"` {
		t.Fatalf("document detail = %d, %+v, ETag %q", detailResponse.Code, detail, detailResponse.Header().Get("ETag"))
	}
	letterResponse := environment.request(t, http.MethodGet, "/api/mobile/v1/applications/app-sent/documents/COVER_LETTER?profileId=profile-1", nil, bearer(token))
	letter := decodeBody[documentDetailResponse](t, letterResponse)
	if letter.Units == nil || len(letter.Units) != 0 || letter.Trimmed != nil {
		t.Errorf("empty letter = units %#v, trimmed %#v", letter.Units, letter.Trimmed)
	}

	versionsResponse := environment.request(t, http.MethodGet, "/api/mobile/v1/applications/app-sent/documents/RESUME/versions?profileId=profile-1", nil, bearer(token))
	versions := decodeBody[versionListResponse](t, versionsResponse)
	if versionsResponse.Code != http.StatusOK || len(versions.Items) != 2 || versions.Items[0].ID != "ver-new" || versions.Items[1].ID != "ver-old" {
		t.Fatalf("versions = %d, %+v", versionsResponse.Code, versions)
	}
	var versionsRaw struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(versionsResponse.Body.Bytes(), &versionsRaw); err != nil {
		t.Fatal(err)
	}
	if _, exists := versionsRaw.Items[0]["units"]; exists {
		t.Error("version list leaked units")
	}
	versionResponse := environment.request(t, http.MethodGet, "/api/mobile/v1/applications/app-sent/documents/RESUME/versions/ver-old?profileId=profile-1", nil, bearer(token))
	version := decodeBody[versionDetailResponse](t, versionResponse)
	if versionResponse.Code != http.StatusOK || version.DocumentID != "doc-resume" || version.Kind != domain.DocumentKindResume || len(version.Units) != 1 || version.Units[0].Text != "Old summary" {
		t.Errorf("version detail = %d, %+v", versionResponse.Code, version)
	}
}

func TestDocumentHTTPScopeAndReadOnly(t *testing.T) {
	t.Parallel()
	environment := newTestAPI(t)
	environment.database.SeedDocuments()
	token := environment.issueToken(t, false)
	readOnly := environment.issueToken(t, true)

	for _, test := range []struct {
		name   string
		path   string
		token  string
		status int
	}{
		{name: "invalid kind", path: "/api/mobile/v1/applications/app-sent/documents/PDF?profileId=profile-1", token: token, status: http.StatusBadRequest},
		{name: "missing profile", path: "/api/mobile/v1/applications/app-sent/documents", token: token, status: http.StatusBadRequest},
		{name: "cross profile", path: "/api/mobile/v1/applications/app-sent/documents?profileId=profile-2", token: token, status: http.StatusNotFound},
		{name: "cross kind version", path: "/api/mobile/v1/applications/app-sent/documents/COVER_LETTER/versions/ver-old?profileId=profile-1", token: token, status: http.StatusNotFound},
		{name: "unknown version", path: "/api/mobile/v1/applications/app-sent/documents/RESUME/versions/missing?profileId=profile-1", token: token, status: http.StatusNotFound},
		{name: "archived", path: "/api/mobile/v1/applications/app-archived/documents?profileId=profile-1", token: token, status: http.StatusNotFound},
		{name: "awaiting review", path: "/api/mobile/v1/applications/app-review/documents?profileId=profile-1", token: token, status: http.StatusNotFound},
		{name: "orphaned", path: "/api/mobile/v1/applications/app-orphan/documents?profileId=profile-1", token: token, status: http.StatusNotFound},
	} {
		t.Run(test.name, func(t *testing.T) {
			response := environment.request(t, http.MethodGet, test.path, nil, bearer(test.token))
			if response.Code != test.status {
				t.Errorf("status = %d, want %d; %s", response.Code, test.status, response.Body.String())
			}
		})
	}

	emptyResponse := environment.request(t, http.MethodGet, "/api/mobile/v1/applications/app-empty/documents?profileId=profile-1", nil, bearer(token))
	empty := decodeBody[documentListResponse](t, emptyResponse)
	if emptyResponse.Code != http.StatusOK || empty.Items == nil || len(empty.Items) != 0 {
		t.Errorf("empty response = %d, %#v", emptyResponse.Code, empty)
	}
	invalidResponse := environment.request(t, http.MethodGet, "/api/mobile/v1/applications/app-invalid/documents/RESUME?profileId=profile-1", nil, bearer(token))
	var invalid map[string]any
	if err := json.Unmarshal(invalidResponse.Body.Bytes(), &invalid); err != nil {
		t.Fatal(err)
	}
	if invalidResponse.Code != http.StatusOK || invalid["units"] != nil || invalid["trimmed"] != nil {
		t.Errorf("invalid content response = %d, %v", invalidResponse.Code, invalid)
	}
	if _, exists := invalid["units"]; !exists {
		t.Error("invalid units key was omitted instead of null")
	}
	if _, exists := invalid["trimmed"]; !exists {
		t.Error("invalid trimmed key was omitted instead of null")
	}

	for _, path := range []string{
		"/api/mobile/v1/applications/app-sent/documents?profileId=profile-1",
		"/api/mobile/v1/applications/app-sent/documents/RESUME?profileId=profile-1",
		"/api/mobile/v1/applications/app-sent/documents/RESUME/versions?profileId=profile-1",
		"/api/mobile/v1/applications/app-sent/documents/RESUME/versions/ver-old?profileId=profile-1",
	} {
		if response := environment.request(t, http.MethodGet, path, nil, bearer(readOnly)); response.Code != http.StatusOK {
			t.Errorf("read-only GET %s = %d", path, response.Code)
		}
	}
	if response := environment.request(t, http.MethodPost, "/api/mobile/v1/applications/app-sent/documents", map[string]any{}, bearer(token)); response.Code != http.StatusMethodNotAllowed {
		t.Errorf("document write route = %d", response.Code)
	}
	if response := environment.request(t, http.MethodDelete, "/api/mobile/v1/session", nil, bearer(readOnly)); response.Code != http.StatusNoContent {
		t.Fatalf("revoke read-only token = %d", response.Code)
	}
	if response := environment.request(t, http.MethodGet, "/api/mobile/v1/applications/app-sent/documents?profileId=profile-1", nil, bearer(readOnly)); response.Code != http.StatusUnauthorized {
		t.Errorf("revoked document read = %d", response.Code)
	}
}
