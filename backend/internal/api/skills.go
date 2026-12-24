package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) skillOrder(w http.ResponseWriter, r *http.Request) {
	q, valid := positionQuery(r, false)
	profile := q.Get("profileId")
	if !valid {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile."})
		return
	}
	if r.Method == http.MethodGet {
		result, err := s.store.ProfileSkillOrder(r.Context(), profile)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, result)
		return
	}
	var input struct {
		Revision  string          `json:"revision"`
		Order     string          `json:"order"`
		Positions json.RawMessage `json:"positions"`
	}
	if e := s.decodeJSON(w, r, &input, 8192); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !draftRevision.MatchString(input.Revision) {
		s.writeValidationError(w, r, map[string]string{"revision": "Refresh skills and use a new request key."})
		return
	}
	edit := domain.SkillOrderEdit{Revision: input.Revision, Order: input.Order}
	if input.Positions != nil {
		// Do not silently coerce a JSON null to index zero.
		var positions []*int
		if json.Unmarshal(input.Positions, &positions) != nil || len(positions) == 0 || len(positions) > 1000 {
			s.writeValidationError(w, r, map[string]string{"positions": "Include every skill once."})
			return
		}
		for _, index := range positions {
			if index == nil {
				s.writeValidationError(w, r, map[string]string{"positions": "Use numeric positions."})
				return
			}
			edit.Positions = append(edit.Positions, *index)
		}
	}
	replayed, err := s.store.ChangeSkillOrder(r.Context(), identityFrom(r).ID, profile, keys[0], edit, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) skills(w http.ResponseWriter, r *http.Request) {
	q, valid := positionQuery(r, false)
	profile := q.Get("profileId")
	if !valid {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile."})
		return
	}
	if r.Method == "GET" {
		result, err := s.store.ProfileSkills(r.Context(), profile)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, result)
		return
	}
	var edit domain.SkillEdit
	if e := s.decodeJSON(w, r, &edit, 2048); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	fields := map[string]string{}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !draftRevision.MatchString(edit.Revision) {
		fields["revision"] = "Refresh the skill list and use a new request key."
	}
	rename := edit.Action == "RENAME_GROUP"
	if !rename && edit.Name != nil {
		*edit.Name = strings.TrimSpace(*edit.Name)
		if *edit.Name == "" || strings.ContainsAny(*edit.Name, "\x00\r\n") {
			fields["name"] = "Enter one skill."
		}
		if len(utf16.Encode([]rune(*edit.Name))) > 100 {
			fields["name"] = "Use at most 100 characters."
		}
	}
	for field, group := range map[string]*string{"group": edit.Group, "fromGroup": edit.FromGroup} {
		if group == nil {
			continue
		}
		*group = strings.TrimSpace(*group)
		if rename && *group == "" {
			fields[field] = "Give the group a name."
		} else if strings.ContainsAny(*group, "\x00\r\n:·") {
			fields[field] = "Use a group without colons, middle dots or line breaks."
		} else if len(utf16.Encode([]rune(*group))) > 60 {
			fields[field] = "Use at most 60 characters."
		}
	}
	switch {
	case rename && edit.Name == nil && edit.FromGroup != nil && edit.Group != nil:
	case (edit.Action == "ADD" || edit.Action == "GROUP") && edit.Name != nil && edit.Group != nil && edit.FromGroup == nil:
	case edit.Action == "REMOVE" && edit.Name != nil && edit.Group == nil && edit.FromGroup == nil:
	default:
		fields["action"] = "Choose a skill action."
	}
	if len(fields) > 0 {
		s.writeValidationError(w, r, fields)
		return
	}
	replay, err := s.store.ChangeProfileSkill(r.Context(), identityFrom(r).ID, profile, keys[0], edit, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(204)
}
