package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// A map alone would silently accept competing action or confirmation values.
// The outer HTTP decoder has already validated a single JSON value.
func profileFields(raw json.RawMessage) resumeFields {
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	fields := make(resumeFields)
	for d.More() {
		token, err := d.Token()
		name, ok := token.(string)
		if err != nil || !ok || fields[name] != nil {
			return nil
		}
		var value json.RawMessage
		if err := d.Decode(&value); err != nil {
			return nil
		}
		fields[name] = value
	}
	return fields
}

func profileCommand(f resumeFields) (domain.ProfileCommand, bool) {
	var c domain.ProfileCommand
	if json.Unmarshal(f["action"], &c.Action) != nil || json.Unmarshal(f["revision"], &c.Revision) != nil || !draftRevision.MatchString(c.Revision) {
		return c, false
	}
	switch c.Action {
	case "DELETE":
		if !f.exact("action", "revision", "confirm") || string(f["confirm"]) != "true" {
			return c, false
		}
		c.Confirm = true
		return c, true
	case "CREATE":
		if !f.exact("action", "revision", "name", "levels") || !profileFields(f["levels"]).exact("from", "to") || json.Unmarshal(f["levels"], &c.Levels) != nil {
			return c, false
		}
	case "COPY", "RENAME":
		if !f.exact("action", "revision", "name") {
			return c, false
		}
	case "TRANSLATE":
		if !f.exact("action", "revision", "name", "language") {
			return c, false
		}
	default:
		return c, false
	}
	if json.Unmarshal(f["name"], &c.Name) != nil {
		return c, false
	}
	return c, true
}

func (s *Server) manageProfile(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	profile := q.Get("profileId")
	if err != nil || len(q) != 1 || len(q["profileId"]) != 1 || !customID(profile) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile."})
		return
	}
	if r.Method == http.MethodGet {
		state, err := s.store.ProfileManagement(r.Context(), profile)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, state)
		return
	}
	var raw json.RawMessage
	if e := s.decodeJSON(w, r, &raw, 4<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	c, ok := profileCommand(profileFields(raw))
	keys := r.Header.Values("Idempotency-Key")
	if !ok || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"profile": "Check the profile change, revision and request key."})
		return
	}
	if c.Action == "TRANSLATE" {
		var language string
		if err := json.Unmarshal(profileFields(raw)["language"], &language); err != nil || !validUnitString(language, 40) || strings.TrimSpace(language) == "" {
			s.writeValidationError(w, r, map[string]string{"profile": "Name the language in under 40 characters."})
			return
		}
		s.handleProfileTranslation(w, r, profile, c.Name, language, c.Revision)
		return
	}
	if c.Action == "DELETE" && !s.config.ProfileDeletion {
		s.writeAPIError(w, r, apiError{status: http.StatusForbidden, code: "deletion_disabled", message: "Profile deletion is disabled."})
		return
	}
	id, replay, err := s.store.ManageProfile(r.Context(), identityFrom(r).ID, profile, keys[0], c, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	s.writeJSON(w, r, http.StatusOK, map[string]string{"profileId": id})
}
