package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) handleDocumentRestore(w http.ResponseWriter, r *http.Request) {
	if !s.config.Standalone || !s.config.GoDocumentWrites || !s.config.DocumentRestore {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	var raw json.RawMessage
	if e := s.decodeJSON(w, r, &raw, 8192); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	q, ok := positionQuery(r, false)
	app, profile := r.PathValue("id"), q.Get("profileId")
	keys := r.Header.Values("Idempotency-Key")
	targets, valid := parseDocumentRestore(raw, app, profile)
	if !ok || !validID(app) || strings.ContainsRune(app+profile, 0) || len(keys) != 1 || !validIdempotencyKey(keys[0]) || !valid {
		s.writeValidationError(w, r, map[string]string{"documents": "Choose one version per document and include all current revisions."})
		return
	}
	replay, err := s.store.RestoreDocuments(r.Context(), identityFrom(r).ID, keys[0], targets, s.now())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	s.writeJSON(w, r, http.StatusOK, map[string]bool{"applied": true})
}

func parseDocumentRestore(raw json.RawMessage, app, profile string) ([]domain.DocumentChangeRequest, bool) {
	fields := profileFields(raw)
	var stamp string
	var documents []domain.JSONObject
	if !utf8.Valid(raw) || !fields.exact("expectedApplicationRevision", "documents") ||
		json.Unmarshal(fields["expectedApplicationRevision"], &stamp) != nil ||
		json.Unmarshal(fields["documents"], &documents) != nil || len(documents) < 1 || len(documents) > 3 {
		return nil, false
	}
	revision, err := domain.ParseDocumentRevision(stamp)
	if err != nil || revision.Nanosecond()%1000000 != 0 {
		return nil, false
	}
	seen := map[domain.DocumentKind]bool{}
	var targets []domain.DocumentChangeRequest
	for _, d := range documents {
		if !resumeFields(d).exact("kind", "documentId", "expectedDocumentRevision", "expectedLatestVersionId", "versionId") {
			return nil, false
		}
		var name, id, latest, version, docStamp string
		for field, dest := range map[string]*string{"kind": &name, "documentId": &id, "expectedLatestVersionId": &latest, "versionId": &version, "expectedDocumentRevision": &docStamp} {
			if json.Unmarshal(d[field], dest) != nil || !validID(*dest) || strings.ContainsRune(*dest, 0) {
				return nil, false
			}
		}
		kind, err := domain.ParseDocumentKind(name)
		if err != nil || seen[kind] {
			return nil, false
		}
		seen[kind] = true
		updated, err := domain.ParseDocumentRevision(docStamp)
		if err != nil || updated.Nanosecond()%1000000 != 0 {
			return nil, false
		}
		targets = append(targets, domain.DocumentChangeRequest{ProfileID: profile, ApplicationID: app, DocumentID: id, Kind: kind,
			ExpectedApplicationRevision: revision, ExpectedDocumentRevision: updated, ExpectedLatestVersionID: &latest,
			Change: domain.DocumentChange{Operation: "restore", VersionID: version}})
	}
	return targets, true
}
