package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) sectionAdditionsEnabled() bool {
	return s.config.Standalone && s.config.DraftSections && s.config.GoDocumentWrites && s.config.DraftSectionAdditions
}

func (s *Server) draftSectionAdditions(w http.ResponseWriter, r *http.Request) {
	if !s.sectionAdditionsEnabled() {
		w.WriteHeader(404)
		return
	}
	q, ok := positionQuery(r, false)
	app, profile := r.PathValue("id"), q.Get("profileId")
	if !ok || !mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(profile) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose an application and profile."})
		return
	}
	var edit *domain.DraftSectionAddition
	var key string
	if r.Method == http.MethodPost {
		var fields domain.JSONObject
		if e := s.decodeJSON(w, r, &fields, 2048); e != nil {
			s.writeAPIError(w, r, *e)
			return
		}
		keys := r.Header.Values("Idempotency-Key")
		edit = &domain.DraftSectionAddition{Confirm: true}
		if len(keys) != 1 || !validIdempotencyKey(keys[0]) || len(fields) != 3 || string(fields["confirm"]) != "true" || json.Unmarshal(fields["section"], &edit.Section) != nil || edit.Section == "" || json.Unmarshal(fields["revision"], &edit.Revision) != nil || !draftRevision.MatchString(edit.Revision) {
			s.writeValidationError(w, r, map[string]string{"section": "Confirm one profile section and its revision."})
			return
		}
		key = keys[0]
	}
	result, replay, err := s.store.DraftSectionAdditions(r.Context(), identityFrom(r).ID, profile, app, key, edit, s.now().UTC(), ai.ProfileResumeUnits)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if edit == nil {
		s.writeJSON(w, r, 200, result)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(204)
}

func (s *Server) resumeSections(w http.ResponseWriter, r *http.Request) {
	q, ok := positionQuery(r, false)
	app := r.PathValue("id")
	if !ok || app != "" && (!mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(q.Get("profileId"))) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile."})
		return
	}
	token, profile, now := identityFrom(r).ID, q.Get("profileId"), s.now().UTC()
	if r.Method == http.MethodGet {
		var result any
		var err error
		if app == "" {
			result, err = s.store.ResumeSections(r.Context(), token, profile, now)
		} else {
			result, err = s.store.DraftSections(r.Context(), token, profile, app, now)
		}
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, result)
		return
	}
	var fields domain.JSONObject
	if e := s.decodeJSON(w, r, &fields, 2048); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	invalid := func() {
		s.writeValidationError(w, r, map[string]string{"action": "Choose a section change and send its revision and request key."})
	}
	var edit domain.ResumeSectionEdit
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) ||
		json.Unmarshal(fields["revision"], &edit.Revision) != nil || !draftRevision.MatchString(edit.Revision) ||
		json.Unmarshal(fields["action"], &edit.Action) != nil {
		invalid()
		return
	}
	switch edit.Action {
	case "TITLE":
		if string(fields["title"]) == "null" || json.Unmarshal(fields["title"], &edit.Title) != nil {
			invalid()
			return
		}
		delete(fields, "title")
		fallthrough
	case "UP", "DOWN", "HIDE", "SHOW":
		if json.Unmarshal(fields["section"], &edit.Section) != nil || edit.Section == "" {
			invalid()
			return
		}
		delete(fields, "section")
	case "ADDRESS", "LABEL", "SHOW_SKILLS", "HIDE_SKILLS":
	case "FOLLOW":
		if app == "" {
			invalid()
			return
		}
	default:
		invalid()
		return
	}
	if len(fields) != 2 {
		invalid()
		return
	}
	var replayed bool
	var err error
	if app == "" {
		replayed, err = s.store.ChangeResumeSections(r.Context(), token, profile, keys[0], edit, now)
	} else {
		replayed, err = s.store.ChangeDraftSections(r.Context(), token, profile, app, keys[0], edit, now)
	}
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
