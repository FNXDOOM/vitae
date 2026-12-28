package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) draftAppearance(w http.ResponseWriter, r *http.Request) {
	q, ok := positionQuery(r, false)
	app, profile := r.PathValue("id"), q.Get("profileId")
	if !ok || !mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(profile) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile and one draft."})
		return
	}
	token, now := identityFrom(r).ID, s.now().UTC()
	if r.Method == http.MethodGet {
		data, err := s.store.DraftAppearance(r.Context(), token, profile, app, now)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, data)
		return
	}
	var fields domain.JSONObject
	if e := s.decodeJSON(w, r, &fields, 2048); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	var edit domain.DraftAppearanceEdit
	dest := map[string]any{"revision": &edit.Revision, "themeId": &edit.ThemeID, "photo": &edit.Photo, "layout": &edit.Layout}
	for key, raw := range fields {
		if dest[key] == nil || string(raw) == "null" || json.Unmarshal(raw, dest[key]) != nil {
			s.writeValidationError(w, r, map[string]string{"appearance": "Check the draft appearance options."})
			return
		}
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !draftRevision.MatchString(edit.Revision) || len(fields) < 2 {
		s.writeValidationError(w, r, map[string]string{"revision": "Send a revision, a change and a request key."})
		return
	}
	replay, err := s.store.ChangeDraftAppearance(r.Context(), token, profile, app, keys[0], edit, now)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
