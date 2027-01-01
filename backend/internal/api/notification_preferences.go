package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func parseNotificationEdit(fields domain.JSONObject) *domain.NotificationEdit {
	var edit domain.NotificationEdit
	if json.Unmarshal(fields["action"], &edit.Action) != nil {
		return nil
	}
	names := []string{"id", "revision", "confirm", "action"}
	switch edit.Action {
	case "event":
		names = append(names, "event", "on")
	case "onlyNew":
		names = append(names, "onlyNew")
	case "resume":
	default:
		return nil
	}
	if !resumeFields(fields).exact(names...) {
		return nil
	}
	raw, err := json.Marshal(fields)
	if err != nil || json.Unmarshal(raw, &edit) != nil || !draftRevision.MatchString(edit.Revision) || !edit.Confirm {
		return nil
	}
	return &edit
}

func (s *Server) browserNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	if !s.config.NotificationPreferences {
		http.NotFound(w, r)
		return
	}
	s.withWebSession(w, r, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			s.storeError(w, r, store.ErrValidation)
			return
		}
		var edit *domain.NotificationEdit
		var key string
		if r.Method == http.MethodPost {
			var fields domain.JSONObject
			if e := s.decodeJSON(w, r, &fields, 4096); e != nil {
				s.writeAPIError(w, r, *e)
				return
			}
			keys := r.Header.Values("Idempotency-Key")
			edit = parseNotificationEdit(fields)
			if len(keys) != 1 || !validIdempotencyKey(keys[0]) || edit == nil {
				s.storeError(w, r, store.ErrValidation)
				return
			}
			key = keys[0]
		}
		view, replay, err := s.store.NotificationPreferences(r.Context(), identityFrom(r).ID, key, edit, s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		if edit == nil {
			s.writeJSON(w, r, http.StatusOK, view)
			return
		}
		if replay {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
