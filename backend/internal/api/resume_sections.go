package api

import (
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) resumeSections(w http.ResponseWriter, r *http.Request) {
	q, ok := positionQuery(r, false)
	if !ok {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile."})
		return
	}
	token, profile, now := identityFrom(r).ID, q.Get("profileId"), s.now().UTC()
	if r.Method == http.MethodGet {
		result, err := s.store.ResumeSections(r.Context(), token, profile, now)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, result)
		return
	}
	var fields map[string]*string
	if e := s.decodeJSON(w, r, &fields, 2048); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	invalid := func() {
		s.writeValidationError(w, r, map[string]string{"action": "Choose a section change and send its revision and request key."})
	}
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || fields["revision"] == nil || !draftRevision.MatchString(*fields["revision"]) || fields["action"] == nil {
		invalid()
		return
	}
	edit := domain.ResumeSectionEdit{Revision: *fields["revision"], Action: *fields["action"]}
	switch edit.Action {
	case "TITLE":
		if fields["title"] == nil {
			invalid()
			return
		}
		edit.Title = *fields["title"]
		delete(fields, "title")
		fallthrough
	case "UP", "DOWN", "HIDE", "SHOW":
		if fields["section"] == nil || *fields["section"] == "" {
			invalid()
			return
		}
		edit.Section = *fields["section"]
		delete(fields, "section")
	case "ADDRESS", "LABEL", "SHOW_SKILLS", "HIDE_SKILLS":
	default:
		invalid()
		return
	}
	if len(fields) != 2 {
		invalid()
		return
	}
	replayed, err := s.store.ChangeResumeSections(r.Context(), token, profile, keys[0], edit, now)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
