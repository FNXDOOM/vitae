package api

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func parseProfileTarget(f resumeFields) (domain.ProfileTargetEdit, bool) {
	var edit domain.ProfileTargetEdit
	if json.Unmarshal(f["action"], &edit.Action) != nil || json.Unmarshal(f["revision"], &edit.Revision) != nil || !draftRevision.MatchString(edit.Revision) {
		return edit, false
	}
	var nested resumeFields
	switch edit.Action {
	case "LEVELS":
		if !f.exact("action", "revision", "levels") || json.Unmarshal(f["levels"], &nested) != nil || !nested.exact("from", "to") ||
			json.Unmarshal(f["levels"], &edit.Levels) != nil {
			return edit, false
		}
	case "WORKPLACE":
		if !f.exact("action", "revision", "workplace") || json.Unmarshal(f["workplace"], &nested) != nil ||
			!nested.exact("modes", "radiusKm", "otherPlaces", "remoteOpenTo", "remoteCountries", "relocate", "relocatePlaces") ||
			json.Unmarshal(f["workplace"], &edit.Workplace) != nil {
			return edit, false
		}
	case "SEEN":
		return edit, f.exact("action", "revision")
	default:
		return edit, false
	}
	return edit, true
}

func (s *Server) profileTarget(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	profile := q.Get("profileId")
	if err != nil || len(q) != 1 || len(q["profileId"]) != 1 || !customID(profile) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile."})
		return
	}
	if r.Method == http.MethodGet {
		state, err := s.store.ProfileTarget(r.Context(), profile)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, state)
		return
	}
	var fields resumeFields
	if e := s.decodeJSON(w, r, &fields, 32<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	edit, ok := parseProfileTarget(fields)
	keys := r.Header.Values("Idempotency-Key")
	if !ok || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"target": "Check the profile preferences, revision and request key."})
		return
	}
	replayed, err := s.store.ChangeProfileTarget(r.Context(), identityFrom(r).ID, profile, keys[0], edit, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
