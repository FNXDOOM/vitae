package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) themes(w http.ResponseWriter, r *http.Request) {
	query, ok := positionQuery(r, false)
	if !ok {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile."})
		return
	}
	profile, token, now := query.Get("profileId"), identityFrom(r).ID, s.now().UTC()
	if r.Method == http.MethodGet {
		data, err := s.store.ThemeLibrary(r.Context(), token, profile, now)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, data)
		return
	}
	var body domain.JSONObject
	if e := s.decodeJSON(w, r, &body, 32768); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	var revision string
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || json.Unmarshal(body["revision"], &revision) != nil || !draftRevision.MatchString(revision) {
		s.writeValidationError(w, r, map[string]string{"revision": "Reload the theme library and submit a request key."})
		return
	}
	replay, err := s.store.ChangeTheme(r.Context(), token, profile, keys[0], body, now)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
