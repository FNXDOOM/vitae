package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func (s *Server) browserNotificationTest(w http.ResponseWriter, r *http.Request) {
	if !s.config.NotificationTests || !s.config.NotificationChannels || len(s.config.NotificationTargets) == 0 {
		http.NotFound(w, r)
		return
	}
	s.withWebSession(w, r, func(w http.ResponseWriter, r *http.Request) {
		keys := r.Header.Values("Idempotency-Key")
		if r.URL.RawQuery != "" || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
			s.storeError(w, r, store.ErrValidation)
			return
		}
		var fields domain.JSONObject
		if e := s.decodeJSON(w, r, &fields, 4096); e != nil {
			s.writeAPIError(w, r, *e)
			return
		}
		var review domain.WebhookReview
		if !resumeFields(fields).exact("id", "revision", "confirm") ||
			json.Unmarshal(fields["id"], &review.ID) != nil ||
			json.Unmarshal(fields["revision"], &review.Revision) != nil ||
			string(fields["confirm"]) != "true" {
			s.storeError(w, r, store.ErrValidation)
			return
		}
		review.Confirm = true
		status, replay, err := s.store.NotificationTest(r.Context(), identityFrom(r).ID, keys[0], s.config.Secret, review, s.config.NotificationTargets, s.sendNotification, s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		if replay {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		s.writeJSON(w, r, 200, map[string]string{"status": status})
	})
}
