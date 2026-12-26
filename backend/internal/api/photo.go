package api

import (
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) photo(w http.ResponseWriter, r *http.Request) {
	q, ok := positionQuery(r, false)
	if !ok {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile."})
		return
	}
	profile := q.Get("profileId")
	if r.Method == http.MethodGet {
		result, err := s.store.ProfilePhoto(r.Context(), profile)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, result)
		return
	}
	var edit domain.PhotoEdit
	if e := s.decodeJSON(w, r, &edit, 704000); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !draftRevision.MatchString(edit.Revision) ||
		edit.Action == "RESTORE" && !validIdempotencyKey(edit.RemovalKey) {
		s.writeValidationError(w, r, map[string]string{"revision": "Refresh the photo and use a new request key."})
		return
	}
	replay, err := s.store.ChangeProfilePhoto(r.Context(), identityFrom(r).ID, profile, keys[0], edit, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
