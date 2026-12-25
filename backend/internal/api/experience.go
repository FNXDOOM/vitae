package api

import (
	"encoding/json"
	"net/http"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) experience(w http.ResponseWriter, r *http.Request) {
	q, ok := positionQuery(r, r.Method == http.MethodGet)
	if !ok || q.Has("saved") {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile and valid cursor."})
		return
	}
	profile := q.Get("profileId")
	if r.Method == http.MethodGet {
		page, err := s.store.ProfileExperience(r.Context(), profile, q.Get("after"))
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, page)
		return
	}
	var input experienceInput
	if e := s.decodeJSON(w, r, &input, 80<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	edit, valid := input.edit()
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !valid {
		s.writeValidationError(w, r, map[string]string{"role": "Send all role fields, the current revision and a request key."})
		return
	}
	replay, err := s.store.ChangeExperience(r.Context(), identityFrom(r).ID, profile, keys[0], edit, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}

// Explicit null clears a date component. Missing fields must never clear it.
type experienceInput struct {
	ID         string          `json:"id"`
	Revision   time.Time       `json:"revision"`
	Role       *string         `json:"role"`
	Company    *string         `json:"company"`
	Location   *string         `json:"location"`
	Descriptor *string         `json:"descriptor"`
	Bullets    *string         `json:"bullets"`
	StartYear  json.RawMessage `json:"startYear"`
	StartMonth json.RawMessage `json:"startMonth"`
	EndYear    json.RawMessage `json:"endYear"`
	EndMonth   json.RawMessage `json:"endMonth"`
	Current    *bool           `json:"current"`
}

func (input experienceInput) edit() (domain.ExperienceEdit, bool) {
	var edit domain.ExperienceEdit
	if !validID(input.ID) || input.Revision.IsZero() ||
		input.Role == nil || input.Company == nil || input.Location == nil || input.Descriptor == nil || input.Bullets == nil || input.Current == nil ||
		json.Unmarshal(input.StartYear, &edit.StartYear) != nil || json.Unmarshal(input.StartMonth, &edit.StartMonth) != nil ||
		json.Unmarshal(input.EndYear, &edit.EndYear) != nil || json.Unmarshal(input.EndMonth, &edit.EndMonth) != nil {
		return edit, false
	}
	edit.ID, edit.Revision = input.ID, input.Revision
	edit.Role, edit.Company, edit.Location = *input.Role, *input.Company, *input.Location
	edit.Descriptor, edit.Bullets, edit.Current = *input.Descriptor, *input.Bullets, *input.Current
	return edit, true
}
