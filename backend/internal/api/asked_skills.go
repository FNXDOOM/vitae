package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func parseAskedSkill(f resumeFields) (domain.AskedSkillEdit, bool) {
	var edit domain.AskedSkillEdit
	if json.Unmarshal(f["revision"], &edit.Revision) != nil || !draftRevision.MatchString(edit.Revision) ||
		json.Unmarshal(f["action"], &edit.Action) != nil || json.Unmarshal(f["key"], &edit.Key) != nil ||
		edit.Key == "" || strings.TrimSpace(edit.Key) != edit.Key || strings.ContainsRune(edit.Key, 0) || len(utf16.Encode([]rune(edit.Key))) > 200 {
		return edit, false
	}
	if f["roleId"] != nil && (json.Unmarshal(f["roleId"], &edit.RoleID) != nil || !customID(edit.RoleID)) {
		return edit, false
	}
	switch edit.Action {
	case "ADD":
		if edit.RoleID == "" {
			return edit, f.exact("revision", "action", "key")
		}
		if !f.exact("revision", "action", "key", "roleId", "did") || json.Unmarshal(f["did"], &edit.Did) != nil ||
			strings.ContainsRune(edit.Did, 0) || len(utf16.Encode([]rune(strings.TrimSpace(edit.Did)))) > 500 {
			return edit, false
		}
	case "HIDE", "NOT_HERE":
		fields := []string{"revision", "action", "key", "on"}
		if edit.Action == "NOT_HERE" {
			fields = append(fields, "roleId")
		}
		if !f.exact(fields...) || json.Unmarshal(f["on"], &edit.On) != nil {
			return edit, false
		}
	default:
		return edit, false
	}
	return edit, true
}

func (s *Server) askedSkills(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	profile := q.Get("profileId")
	if err != nil || len(q) != 1 || len(q["profileId"]) != 1 || !customID(profile) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile."})
		return
	}
	now := s.now().UTC()
	if r.Method == http.MethodGet {
		result, err := s.store.ProfileAskedSkills(r.Context(), profile, now)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, result)
		return
	}
	var fields resumeFields
	if e := s.decodeJSON(w, r, &fields, 16<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	edit, ok := parseAskedSkill(fields)
	keys := r.Header.Values("Idempotency-Key")
	if !ok || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"skill": "Check the suggestion, revision and request key."})
		return
	}
	replayed, err := s.store.ChangeAskedSkill(r.Context(), identityFrom(r).ID, profile, keys[0], edit, now)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
