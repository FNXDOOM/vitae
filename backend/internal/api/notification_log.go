package api

import (
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func (s *Server) browserNotificationLog(w http.ResponseWriter, r *http.Request) {
	if !s.config.NotificationLog {
		http.NotFound(w, r)
		return
	}
	s.withWebSession(w, r, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			s.storeError(w, r, store.ErrValidation)
			return
		}
		view, err := s.store.NotificationLog(r.Context(), identityFrom(r).ID, s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, view)
	})
}
