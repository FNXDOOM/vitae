package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) resumeSettings(w http.ResponseWriter, r *http.Request) {
	q, ok := positionQuery(r, false)
	if !ok {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile."})
		return
	}
	profile, token, now := q.Get("profileId"), identityFrom(r).ID, s.now().UTC()
	if r.Method == http.MethodGet {
		data, err := s.store.ResumeSettings(r.Context(), token, profile, now)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, data)
		return
	}
	var fields map[string]json.RawMessage
	if e := s.decodeJSON(w, r, &fields, 2048); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	var edit domain.ResumeSettingsEdit
	dest := map[string]any{"revision": &edit.Revision, "themeId": &edit.ThemeID, "language": &edit.Language, "fit": &edit.Fit, "projects": &edit.Projects, "items": &edit.Items}
	for key, raw := range fields {
		if dest[key] == nil || string(raw) == "null" || json.Unmarshal(raw, dest[key]) != nil {
			s.writeValidationError(w, r, map[string]string{"settings": "Check the résumé settings."})
			return
		}
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !draftRevision.MatchString(edit.Revision) || len(fields) < 2 {
		s.writeValidationError(w, r, map[string]string{"revision": "Reload and submit a change with a request key."})
		return
	}
	replayed, err := s.store.ChangeResumeSettings(r.Context(), token, profile, keys[0], edit, now)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
