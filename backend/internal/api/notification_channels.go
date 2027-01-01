package api

import (
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func (s *Server) browserNotificationChannels(w http.ResponseWriter, r *http.Request) {
	if !s.config.NotificationChannels {
		http.NotFound(w, r)
		return
	}
	s.withWebSession(w, r, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			s.storeError(w, r, store.ErrValidation)
			return
		}
		var fields domain.JSONObject
		var key string
		if r.Method == http.MethodPost {
			keys := r.Header.Values("Idempotency-Key")
			if len(keys) != 1 || !validIdempotencyKey(keys[0]) {
				s.storeError(w, r, store.ErrValidation)
				return
			}
			key = keys[0]
			if e := s.decodeJSON(w, r, &fields, 32<<10); e != nil {
				s.writeAPIError(w, r, *e)
				return
			}
		}
		view, replay, err := s.store.NotificationChannels(r.Context(), identityFrom(r).ID, key, s.config.Secret, fields, s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		if fields == nil {
			s.writeJSON(w, r, http.StatusOK, view)
			return
		}
		if replay {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
