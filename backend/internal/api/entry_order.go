package api

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) entryOrderEnabled() bool {
	c := s.config
	return c.ProfileEntryOrder && (c.ProfileExperience || c.ProfileProjects || c.ProfileEducation)
}

func (s *Server) entryOrder(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	profile := q.Get("profileId")
	kind := domain.EntryKind(q.Get("section"))
	enabled, known := map[domain.EntryKind]bool{
		domain.Roles: s.config.ProfileExperience, domain.Projects: s.config.ProfileProjects, domain.Education: s.config.ProfileEducation,
	}[kind]
	if err != nil || len(q) != 2 || len(q["profileId"]) != 1 || len(q["section"]) != 1 || !customID(profile) || !known {
		s.writeValidationError(w, r, map[string]string{"section": "Choose a profile and a valid section."})
		return
	}
	if !enabled {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method == http.MethodGet {
		order, err := s.store.ProfileEntryOrder(r.Context(), profile, kind)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, order)
		return
	}
	var fields resumeFields
	if e := s.decodeJSON(w, r, &fields, 128<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	edit, ok := parseEntryOrder(fields, kind)
	keys := r.Header.Values("Idempotency-Key")
	if !ok || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"order": "Check the order, revision and request key."})
		return
	}
	replayed, err := s.store.ChangeEntryOrder(r.Context(), identityFrom(r).ID, profile, keys[0], edit, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}

func parseEntryOrder(f resumeFields, kind domain.EntryKind) (domain.EntryOrderEdit, bool) {
	edit := domain.EntryOrderEdit{Section: kind}
	if json.Unmarshal(f["order"], &edit.Order) != nil || json.Unmarshal(f["revision"], &edit.Revision) != nil || !draftRevision.MatchString(edit.Revision) {
		return edit, false
	}
	if edit.Order == "date" {
		return edit, f.exact("revision", "order")
	}
	if edit.Order != "manual" || !f.exact("revision", "order", "ids") || json.Unmarshal(f["ids"], &edit.IDs) != nil || len(edit.IDs) > domain.MaxOrderedEntries {
		return edit, false
	}
	seen := make(map[string]bool, len(edit.IDs))
	for _, id := range edit.IDs {
		if !customID(id) || seen[id] {
			return edit, false
		}
		seen[id] = true
	}
	return edit, true
}
