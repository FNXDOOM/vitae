package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func (s *Server) browserWritingSettings(w http.ResponseWriter, r *http.Request) {
	if !s.config.WritingSettings {
		http.NotFound(w, r)
		return
	}
	s.withWebSession(w, r, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			s.storeError(w, r, store.ErrValidation)
			return
		}
		var edit *domain.WritingEdit
		var key string
		if r.Method == http.MethodPost {
			var fields domain.JSONObject
			if e := s.decodeJSON(w, r, &fields, 8192); e != nil {
				s.writeAPIError(w, r, *e)
				return
			}
			keys := r.Header.Values("Idempotency-Key")
			edit = &domain.WritingEdit{}
			if len(keys) != 1 || !validIdempotencyKey(keys[0]) ||
				!resumeFields(fields).exact("revision", "confirm", "changes") ||
				json.Unmarshal(fields["confirm"], &edit.Confirm) != nil || !edit.Confirm ||
				json.Unmarshal(fields["changes"], &edit.Changes) != nil ||
				json.Unmarshal(fields["revision"], &edit.Revision) != nil || !draftRevision.MatchString(edit.Revision) {
				s.storeError(w, r, store.ErrValidation)
				return
			}
			key = keys[0]
		}
		settings, replay, err := s.store.WritingSettings(r.Context(), identityFrom(r).ID, key, edit, s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		if edit == nil {
			s.writeJSON(w, r, 200, settings)
			return
		}
		if replay {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
