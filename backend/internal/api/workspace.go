package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) workspaceAreas() map[string]bool {
	c := s.config
	return map[string]bool{
		"facts": c.WorkspaceFacts, "preferences": c.WorkspacePreferences,
		"agent": c.WorkspaceAgent, "applications": c.WorkspaceApplications,
		"startups": c.WorkspaceStartups, "gap": c.WorkspaceGap,
		"postings": c.WorkspacePostings, "jump": c.WorkspaceJump,
	}
}

func (s *Server) workspace(w http.ResponseWriter, r *http.Request) {
	invalid := func() {
		s.writeValidationError(w, r, map[string]string{"workspace": "Check the selected area, scope and command."})
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	scope := domain.WorkspaceScope{Area: q.Get("area"), Profile: q.Get("profileId"), Application: q.Get("applicationId"), Query: q.Get("q")}
	scope.SearchDefaults = scope.Area == "agent" && s.config.ProfileTarget && s.config.ProfileBasics
	if scope.Area == "preferences" {
		scope.DisableArbeitsagentur = s.config.DisableArbeitsagentur
		scope.JobSource = s.config.JobSource
	}
	if err != nil || !s.workspaceAreas()[scope.Area] || !customID(scope.Profile) {
		invalid()
		return
	}
	for k, v := range q {
		if len(v) != 1 {
			invalid()
			return
		}
		switch k {
		case "area", "profileId":
		case "applicationId":
			if scope.Area != "facts" || !customID(scope.Application) {
				invalid()
				return
			}
		case "q":
			if scope.Area != "jump" || !utf8.ValidString(scope.Query) || len(utf16.Encode([]rune(scope.Query))) > 200 {
				invalid()
				return
			}
		default:
			invalid()
			return
		}
	}
	if r.Method == "GET" {
		view, err := s.store.Workspace(r.Context(), scope, s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, view)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	if scope.Area == "jump" || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		invalid()
		return
	}
	var raw json.RawMessage
	if e := s.decodeJSON(w, r, &raw, 640<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	fields := profileFields(raw)
	var c map[string]any
	if fields == nil || !utf8.Valid(raw) || json.Unmarshal(raw, &c) != nil {
		invalid()
		return
	}
	for _, k := range []string{"query", "changes"} {
		if fields[k] != nil && profileFields(fields[k]) == nil {
			invalid()
			return
		}
	}
	revision, _ := c["revision"].(string)
	action, _ := c["action"].(string)
	if action == "ACCEPT" && scope.DisableArbeitsagentur {
		s.writeAPIError(w, r, apiError{status: 403, code: "source_disabled", message: "This source is disabled."})
		return
	}
	if !draftRevision.MatchString(revision) || action == "" {
		invalid()
		return
	}
	if (action == "DELETE" || action == "DELETE_SEARCH" || action == "REMOVE" && scope.Area != "facts") && !s.config.WorkspaceDeletion {
		s.writeAPIError(w, r, apiError{status: 403, code: "deletion_disabled", message: "Permanent removal is disabled."})
		return
	}
	replay, err := s.store.ChangeWorkspace(r.Context(), scope, identityFrom(r).ID, keys[0], c, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	s.writeJSON(w, r, 200, map[string]bool{"ok": true})
}
