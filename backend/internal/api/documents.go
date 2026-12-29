package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type documentSummaryResponse struct {
	ID           string              `json:"id"`
	Kind         domain.DocumentKind `json:"kind"`
	ThemeID      *string             `json:"themeId"`
	WrittenWith  *string             `json:"writtenWith"`
	UpdatedAt    time.Time           `json:"updatedAt"`
	Revision     string              `json:"revision"`
	VersionCount int                 `json:"versionCount"`
	TrimmedCount int                 `json:"trimmedCount"`
}

type documentDetailResponse struct {
	documentSummaryResponse
	Units   []domain.DocumentUnit `json:"units"`
	Trimmed []domain.TrimmedEntry `json:"trimmed"`
	store.DocumentEditor
}

type documentListResponse struct {
	Items []documentSummaryResponse `json:"items"`
}

type versionSummaryResponse struct {
	ID          string              `json:"id"`
	Cause       domain.VersionCause `json:"cause"`
	Detail      string              `json:"detail"`
	WrittenWith *string             `json:"writtenWith"`
	CreatedAt   time.Time           `json:"createdAt"`
}

type versionDetailResponse struct {
	versionSummaryResponse
	DocumentID string                `json:"documentId"`
	Kind       domain.DocumentKind   `json:"kind"`
	Units      []domain.DocumentUnit `json:"units"`
}

type versionListResponse struct {
	Items []versionSummaryResponse `json:"items"`
}

func (s *Server) handleListDocuments(writer http.ResponseWriter, request *http.Request) {
	applicationID, profileID, fields := documentScopeFields(request)
	if len(fields) > 0 {
		s.writeValidationError(writer, request, fields)
		return
	}
	documents, err := s.store.ListDocuments(request.Context(), applicationID, profileID)
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	items := make([]documentSummaryResponse, 0, len(documents))
	for _, document := range documents {
		items = append(items, newDocumentSummaryResponse(document))
	}
	s.writeJSON(writer, request, http.StatusOK, documentListResponse{Items: items})
}

func (s *Server) handleGetDocument(writer http.ResponseWriter, request *http.Request) {
	applicationID, profileID, fields := documentScopeFields(request)
	kind := documentRequestKind(request, fields)
	if len(fields) > 0 {
		s.writeValidationError(writer, request, fields)
		return
	}
	var document domain.Document
	var editor store.DocumentEditor
	var err error
	var options store.EditorOptions
	query := request.URL.Query()
	if query.Get("parts") == "true" || query.Get("undo") == "true" {
		identity := identityFrom(request)
		caps := s.capabilities(identity)
		options.Parts = kind != domain.DocumentKindEmail && query.Get("parts") == "true" && caps["documents.parts"]
		undo := "documents.undoRewrite"
		if kind == domain.DocumentKindEmail {
			undo = "documents.undoEmailRewrite"
		}
		if query.Get("undo") == "true" && caps[undo] {
			options.UndoToken = identity.ID
		}
	}
	if options.Parts || options.UndoToken != "" {
		document, editor, err = s.store.GetEditorDocument(request.Context(), applicationID, profileID, kind, options, s.now())
	} else {
		document, err = s.store.GetDocument(request.Context(), applicationID, profileID, kind)
	}
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	summary := newDocumentSummaryResponse(document)
	// Editor controls depend on live data outside this document.
	if editor.Parts == nil && options.UndoToken == "" {
		writer.Header().Set("ETag", `"`+summary.Revision+`"`)
	}
	s.writeJSON(writer, request, http.StatusOK, documentDetailResponse{
		documentSummaryResponse: summary,
		Units:                   document.Units,
		Trimmed:                 document.Trimmed,
		DocumentEditor:          editor,
	})
}

func (s *Server) handleListDocumentVersions(writer http.ResponseWriter, request *http.Request) {
	applicationID, profileID, fields := documentScopeFields(request)
	kind := documentRequestKind(request, fields)
	if len(fields) > 0 {
		s.writeValidationError(writer, request, fields)
		return
	}
	versions, err := s.store.ListDocumentVersions(request.Context(), applicationID, profileID, kind)
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	items := make([]versionSummaryResponse, 0, len(versions))
	for _, version := range versions {
		items = append(items, newVersionSummaryResponse(version))
	}
	s.writeJSON(writer, request, http.StatusOK, versionListResponse{Items: items})
}

func (s *Server) handleGetDocumentVersion(writer http.ResponseWriter, request *http.Request) {
	applicationID, profileID, fields := documentScopeFields(request)
	kind := documentRequestKind(request, fields)
	versionID := request.PathValue("versionId")
	if !validID(versionID) {
		fields["versionId"] = "Choose a valid document version."
	}
	if len(fields) > 0 {
		s.writeValidationError(writer, request, fields)
		return
	}
	version, err := s.store.GetDocumentVersion(request.Context(), domain.DocumentVersionScope{
		ApplicationID: applicationID,
		ProfileID:     profileID,
		Kind:          kind,
		VersionID:     versionID,
	})
	if err != nil {
		s.storeError(writer, request, err)
		return
	}
	s.writeJSON(writer, request, http.StatusOK, versionDetailResponse{
		versionSummaryResponse: newVersionSummaryResponse(version),
		DocumentID:             version.DocumentID,
		Kind:                   version.Kind,
		Units:                  version.Units,
	})
}

func documentScopeFields(request *http.Request) (string, string, map[string]string) {
	applicationID := request.PathValue("id")
	profileID := strings.TrimSpace(request.URL.Query().Get("profileId"))
	fields := map[string]string{}
	if !validID(applicationID) {
		fields["id"] = "Choose a valid application."
	}
	if !validID(profileID) {
		fields["profileId"] = "Choose a valid profile."
	}
	return applicationID, profileID, fields
}

func documentRequestKind(request *http.Request, fields map[string]string) domain.DocumentKind {
	kind, err := domain.ParseDocumentKind(request.PathValue("kind"))
	if err != nil {
		fields["kind"] = "Choose RESUME, COVER_LETTER, or EMAIL."
		return ""
	}
	return kind
}

func newDocumentSummaryResponse(document domain.Document) documentSummaryResponse {
	updatedAt := document.UpdatedAt.UTC()
	return documentSummaryResponse{
		ID:           document.ID,
		Kind:         document.Kind,
		ThemeID:      document.ThemeID,
		WrittenWith:  document.WrittenWith,
		UpdatedAt:    updatedAt,
		Revision:     updatedAt.Format(time.RFC3339Nano),
		VersionCount: document.VersionCount,
		TrimmedCount: len(document.Trimmed),
	}
}

func newVersionSummaryResponse(version domain.DocumentVersion) versionSummaryResponse {
	return versionSummaryResponse{
		ID:          version.ID,
		Cause:       version.Cause,
		Detail:      version.Detail,
		WrittenWith: version.WrittenWith,
		CreatedAt:   version.CreatedAt.UTC(),
	}
}
