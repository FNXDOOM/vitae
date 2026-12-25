package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Require an exact set of keys, including explicit nulls for cleared dates.
func decodeProfileEntry(kind domain.EntryKind, raw json.RawMessage) (*domain.ProfileEntry, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil, false
	}
	required := []string{"id", "revision", "current"}
	if kind == domain.Projects {
		required = append(required, "name", "link", "bullets", "skillIds")
	} else {
		required = append(required, "degree", "school", "notes")
	}
	if len(fields) != len(required)+4 {
		return nil, false
	}
	for _, key := range required {
		if data, ok := fields[key]; !ok || string(data) == "null" {
			return nil, false
		}
	}
	for _, key := range []string{"startYear", "startMonth", "endYear", "endMonth"} {
		if _, ok := fields[key]; !ok {
			return nil, false
		}
	}
	var entry domain.ProfileEntry
	if json.Unmarshal(raw, &entry) != nil || !validID(entry.ID) || entry.Revision.IsZero() {
		return nil, false
	}
	if kind == domain.Projects && !validSkillIDs(entry.SkillIDs) {
		return nil, false
	}
	return &entry, true
}

type profileEntryInput struct {
	Action   string          `json:"action"`
	Entry    json.RawMessage `json:"entry"`
	SkillID  *string         `json:"skillId"`
	Attached *bool           `json:"attached"`
	Name     *string         `json:"name"`
}

func (in profileEntryInput) command(kind domain.EntryKind) (domain.ProfileEntryCommand, bool) {
	c := domain.ProfileEntryCommand{Action: in.Action}
	if in.Action != "LINK" && (in.SkillID != nil || in.Attached != nil) || in.Action != "ATTACH" && in.Name != nil {
		return c, false
	}
	switch in.Action {
	case "CREATE":
		return c, in.Entry == nil
	case "SAVE", "REMOVE", "RESTORE":
	case "LINK":
		if kind != domain.Projects || in.SkillID == nil || !validID(*in.SkillID) || in.Attached == nil {
			return c, false
		}
		c.SkillID, c.Attached = *in.SkillID, *in.Attached
	case "ATTACH":
		if kind != domain.Projects || in.Name == nil {
			return c, false
		}
		c.Name = strings.TrimSpace(*in.Name)
		if !validAttachedSkillName(c.Name) {
			return c, false
		}
	default:
		return c, false
	}
	var ok bool
	c.Entry, ok = decodeProfileEntry(kind, in.Entry)
	return c, ok
}

func (s *Server) profileEntries(kind domain.EntryKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		get := r.Method == http.MethodGet
		q, ok := positionQuery(r, get)
		if !ok || q.Has("saved") {
			s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile and valid cursor."})
			return
		}
		profile := q.Get("profileId")
		device := identityFrom(r)
		if get {
			choices := kind == domain.Projects && s.config.ProfileSkills && !device.ReadOnly && !q.Has("after")
			page, err := s.store.ProfileEntries(r.Context(), kind, profile, q.Get("after"), choices)
			if err != nil {
				s.storeError(w, r, err)
				return
			}
			s.writeJSON(w, r, http.StatusOK, page)
			return
		}
		var input profileEntryInput
		if e := s.decodeJSON(w, r, &input, 192<<10); e != nil {
			s.writeAPIError(w, r, *e)
			return
		}
		if kind == domain.Projects && !s.config.ProfileSkills && (input.Action == "LINK" || input.Action == "ATTACH") {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		keys := r.Header.Values("Idempotency-Key")
		c, ok := input.command(kind)
		if !ok || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
			s.writeValidationError(w, r, map[string]string{"action": "Check the action, entry and request key."})
			return
		}
		id, replay, err := s.store.ChangeProfileEntry(r.Context(), kind, device.ID, profile, keys[0], c, s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		if replay {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		if c.Action == "CREATE" {
			s.writeJSON(w, r, http.StatusOK, map[string]string{"id": id})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
