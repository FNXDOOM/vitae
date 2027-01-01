package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func (s *Server) browserWebhookKey(rotate bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.config.NotificationPreferences || !s.config.WebhookKeys {
			http.NotFound(w, r)
			return
		}
		s.withWebSession(w, r, func(w http.ResponseWriter, r *http.Request) {
			keys := r.Header.Values("Idempotency-Key")
			if r.URL.RawQuery != "" || (!rotate && len(keys) != 0) || (rotate && (len(keys) != 1 || !validIdempotencyKey(keys[0]))) {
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
				json.Unmarshal(fields["revision"], &review.Revision) != nil || !draftRevision.MatchString(review.Revision) ||
				json.Unmarshal(fields["confirm"], &review.Confirm) != nil || !review.Confirm {
				s.storeError(w, r, store.ErrValidation)
				return
			}
			value, replay, err := s.store.WebhookKey(r.Context(), identityFrom(r).ID, r.Header.Get("Idempotency-Key"), s.config.Secret, review, rotate, s.now().UTC())
			if err != nil {
				s.storeError(w, r, err)
				return
			}
			if rotate {
				if replay {
					w.Header().Set("Idempotency-Replayed", "true")
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			s.writeJSON(w, r, http.StatusOK, map[string]string{"secret": value})
		})
	}
}
