package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) messageDraft(w http.ResponseWriter, r *http.Request) {
	q, ok := positionQuery(r, false)
	app, profile := r.PathValue("id"), q.Get("profileId")
	if !ok || !mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(profile) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile and application."})
		return
	}
	token, now := identityFrom(r).ID, s.now().UTC()
	if r.Method == http.MethodGet {
		result, err := s.store.ApplicationMessage(r.Context(), token, profile, app, now)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, result)
		return
	}
	var fields domain.JSONObject
	if e := s.decodeJSON(w, r, &fields, 128<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	var change domain.MessageDraftChange
	dest := map[string]any{"action": &change.Action, "revision": &change.Revision, "subject": &change.Subject, "body": &change.Body}
	for name, v := range fields {
		if dest[name] == nil || len(v) == 0 || v[0] != '"' || json.Unmarshal(v, dest[name]) != nil {
			s.writeValidationError(w, r, map[string]string{"message": "Check the message fields."})
			return
		}
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !draftRevision.MatchString(change.Revision) {
		s.writeValidationError(w, r, map[string]string{"revision": "Provide a message revision and request key."})
		return
	}
	replay, err := s.store.ChangeApplicationMessage(r.Context(), token, profile, app, keys[0], change, now)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
