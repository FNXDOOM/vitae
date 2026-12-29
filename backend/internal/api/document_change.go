package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) documentWritesReady() bool {
	return s.config.GoDocumentWrites && (s.config.Standalone || s.config.NextInternalURL != "")
}

func isDocumentChangeRequest(request *http.Request) bool {
	if !strings.HasSuffix(request.URL.Path, "/changes") {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(request.URL.Path, "/"), "/")
	return len(parts) == 8 && strings.Join(parts[:4], "/") == "api/mobile/v1/applications" && parts[5] == "documents"
}

type publicDocumentChange struct {
	DocumentID                  string          `json:"documentId"`
	ExpectedApplicationRevision string          `json:"expectedApplicationRevision"`
	ExpectedDocumentRevision    string          `json:"expectedDocumentRevision"`
	ExpectedLatestVersionID     json.RawMessage `json:"expectedLatestVersionId"`
	Change                      json.RawMessage `json:"change"`
}

func parseDocumentChange(raw json.RawMessage) (documentChange, bool) {
	var change documentChange
	fields := profileFields(raw)
	if fields == nil || json.Unmarshal(raw, &change) != nil {
		return change, false
	}
	switch change.Operation {
	case "edit":
		return change, fields.exact("operation", "unitId", "expected", "text") &&
			validRegenerationUnitID(change.UnitID) && validUnitString(*change.Text, 10000) && !strings.ContainsRune(*change.Text, 0)
	case "restore":
		return change, fields.exact("operation", "versionId") && validID(change.VersionID)
	case "undoEmailRewrite":
		return change, fields.exact("operation", "jobId") && validID(change.JobID) && !strings.ContainsRune(change.JobID, 0)
	case "undoRewrite":
		return change, fields.exact("operation", "unitId", "jobId") && validID(change.JobID) && !strings.ContainsRune(change.JobID, 0) &&
			validRegenerationUnitID(change.UnitID) && !strings.ContainsRune(change.UnitID, 0)
	case "leaveOut":
		return change, validRegenerationUnitID(change.UnitID) && (fields.exact("operation", "unitId") ||
			fields.exact("operation", "unitId", "expected") && validUnitString(*change.Expected, 2000) && !strings.ContainsRune(*change.Expected, 0))
	case "putBack":
		return change, fields.exact("operation", "unitId", "index") && validRegenerationUnitID(change.UnitID) && *change.Index >= 0
	case "move":
		return change, fields.exact("operation", "unitId", "direction") && validRegenerationUnitID(change.UnitID) &&
			(change.Direction == "earlier" || change.Direction == "later")
	case "addParagraph":
		return change, fields.exact("operation", "unitId", "text") && validRegenerationUnitID(change.UnitID) &&
			validUnitString(*change.Text, 5000) && strings.TrimSpace(*change.Text) != "" && !strings.ContainsRune(*change.Text, 0)
	}
	return change, false
}

func (s *Server) handleDocumentChange(w http.ResponseWriter, r *http.Request) {
	if !s.documentWritesReady() {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var raw json.RawMessage
	if problem := s.decodeJSON(w, r, &raw, 64*1024); problem != nil {
		s.writeAPIError(w, r, *problem)
		return
	}
	var input publicDocumentChange
	parts := profileFields(raw)
	if !utf8.Valid(raw) || len(parts) != 5 || parts["expectedLatestVersionId"] == nil ||
		parts["documentId"] == nil || parts["expectedApplicationRevision"] == nil || parts["expectedDocumentRevision"] == nil ||
		parts["change"] == nil || json.Unmarshal(raw, &input) != nil {
		s.writeValidationError(w, r, map[string]string{"change": "Send one complete document change."})
		return
	}
	app, profile, fields := documentScopeFields(r)
	kind := documentRequestKind(r, fields)
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["profileId"]) != 1 || query.Get("profileId") != profile {
		fields["profileId"] = "Choose one profile."
	}
	if !validID(input.DocumentID) {
		fields["documentId"] = "Choose a document."
	}
	var latest *string
	if json.Unmarshal(input.ExpectedLatestVersionID, &latest) != nil || (latest != nil && !validID(*latest)) {
		fields["expectedLatestVersionId"] = "Send the newest version ID or null for empty history."
	}
	appRevision, err := domain.ParseDocumentRevision(input.ExpectedApplicationRevision)
	if err != nil || appRevision.Nanosecond()%1000000 != 0 {
		fields["expectedApplicationRevision"] = "Choose a valid application revision."
	}
	docRevision, err := domain.ParseDocumentRevision(input.ExpectedDocumentRevision)
	if err != nil || docRevision.Nanosecond()%1000000 != 0 {
		fields["expectedDocumentRevision"] = "Choose a valid document revision."
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		fields["idempotencyKey"] = "Choose one valid idempotency key."
	}
	change, ok := parseDocumentChange(input.Change)
	if change.Operation == "undoEmailRewrite" {
		if !s.capabilities(identityFrom(r))["documents.undoEmailRewrite"] {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		ok = ok && kind == domain.DocumentKindEmail && latest != nil
	}
	if change.Operation == "undoRewrite" {
		if !s.capabilities(identityFrom(r))["documents.undoRewrite"] {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		ok = ok && kind != domain.DocumentKindEmail
	}
	if change.DraftPart() {
		if !s.config.Standalone || !s.config.DraftParts {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if kind == domain.DocumentKindEmail || ((change.Operation == "addParagraph" || change.Expected != nil) && kind != domain.DocumentKindCoverLetter) ||
			strings.ContainsRune(change.UnitID, 0) {
			ok = false
		}
	}
	if !ok {
		fields["change"] = "Send one complete, supported document change."
	}
	if len(fields) != 0 {
		s.writeValidationError(w, r, fields)
		return
	}
	// Both writers check visibility and the receipt before freshness under
	// lock. A preflight revision check here would reject valid lost replies.
	command := documentChangeRequest{
		ApplicationID: app, ProfileID: profile, Kind: kind, DocumentID: input.DocumentID,
		ExpectedApplicationRevision: appRevision, ExpectedDocumentRevision: docRevision,
		ExpectedLatestVersionID: latest, IdempotencyKey: keys[0], Change: change,
	}
	if encoded, err := json.Marshal(command); err != nil || len(encoded) > 64*1024 {
		s.writeAPIError(w, r, apiError{status: 413, code: "payload_too_large", message: "The document change is too large."})
		return
	}
	var replayed bool
	if s.config.Standalone {
		replayed, err = s.store.ChangeDocument(r.Context(), identityFrom(r).ID, command, s.now())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
	} else {
		replayed, err = s.callDocumentChange(r.Context(), r.Header.Get("Authorization"), command)
		if err != nil {
			s.writeInternalError(w, r, err, false)
			return
		}
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	s.writeJSON(w, r, http.StatusOK, map[string]bool{"applied": true})
}
