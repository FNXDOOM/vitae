package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) languages(w http.ResponseWriter, r *http.Request) {
	q, ok := positionQuery(r, false)
	if !ok {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile."})
		return
	}
	profile := q.Get("profileId")
	if r.Method == http.MethodGet {
		list, err := s.store.ProfileLanguages(r.Context(), profile)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, list)
		return
	}
	var input struct {
		Revision      string          `json:"revision"`
		Action        string          `json:"action"`
		ConfirmShared bool            `json:"confirmShared"`
		ID            json.RawMessage `json:"id"`
		Name          json.RawMessage `json:"name"`
		Level         json.RawMessage `json:"level"`
	}
	if e := s.decodeJSON(w, r, &input, 4096); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !draftRevision.MatchString(input.Revision) {
		s.writeValidationError(w, r, map[string]string{"revision": "Refresh languages and use a new request key."})
		return
	}
	edit := domain.LanguageEdit{Revision: input.Revision, Action: input.Action, ConfirmShared: input.ConfirmShared}
	for field, raw := range map[*string]json.RawMessage{&edit.ID: input.ID, &edit.Name: input.Name, &edit.Level: input.Level} {
		if raw != nil && (json.Unmarshal(raw, field) != nil || *field == "") {
			s.writeValidationError(w, r, map[string]string{"action": "Use nonempty language fields."})
			return
		}
	}
	replay, err := s.store.ChangeLanguage(r.Context(), identityFrom(r).ID, profile, keys[0], edit, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
