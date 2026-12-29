package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func customID(id string) bool {
	return validID(id) && !strings.ContainsRune(id, 0)
}

func completeCustomItem(raw json.RawMessage, item domain.CustomItem) bool {
	var f resumeFields
	if !customID(item.ID) || json.Unmarshal(raw, &f) != nil {
		return false
	}
	for _, date := range []string{"startYear", "startMonth", "endYear", "endMonth"} {
		if _, ok := f[date]; !ok {
			return false
		}
		delete(f, date)
	}
	return f.exact("id", "title", "subtitle", "current", "details", "link", "onResumes")
}

func completeCustomSection(raw json.RawMessage, section *domain.CustomSection) bool {
	if section == nil || !customID(section.ID) || !draftRevision.MatchString(section.Revision) {
		return false
	}
	var f resumeFields
	if json.Unmarshal(raw, &f) != nil || !f.exact("id", "title", "format", "countsAs", "revision", "items") {
		return false
	}
	var rows []json.RawMessage
	if len(section.Items) > domain.MaxCustomItems || json.Unmarshal(f["items"], &rows) != nil || len(rows) != len(section.Items) {
		return false
	}
	for i, row := range rows {
		if !completeCustomItem(row, section.Items[i]) {
			return false
		}
	}
	return true
}

func validCustomCommand(raw json.RawMessage, c *domain.CustomCommand) bool {
	var f resumeFields
	if json.Unmarshal(raw, &f) != nil || json.Unmarshal(raw, c) != nil {
		return false
	}
	switch c.Action {
	case "CREATE":
		return f.exact("action", "title", "format", "countsAs")
	case "REMOVE", "RESTORE":
		return f.exact("action", "section") && completeCustomSection(f["section"], c.Section)
	}
	if !customID(c.SectionID) || !draftRevision.MatchString(c.Revision) {
		return false
	}
	switch c.Action {
	case "SAVE":
		// Format changes require a separate confirmed draft revision.
		return f.exact("action", "sectionId", "revision", "title", "countsAs")
	case "CREATE_ITEM":
		return f.exact("action", "sectionId", "revision", "title")
	case "SAVE_ITEM", "REMOVE_ITEM", "RESTORE_ITEM":
		return f.exact("action", "sectionId", "revision", "item") && c.Item != nil && completeCustomItem(f["item"], *c.Item)
	case "REORDER":
		if !f.exact("action", "sectionId", "revision", "ids") || len(c.IDs) > domain.MaxCustomItems {
			return false
		}
		for _, id := range c.IDs {
			if !customID(id) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func (s *Server) customSectionFormat(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	profile, id := q.Get("profileId"), q.Get("sectionId")
	if err != nil || len(q) != 2 || len(q["profileId"]) != 1 || len(q["sectionId"]) != 1 || !customID(profile) || !customID(id) {
		s.writeValidationError(w, r, map[string]string{"sectionId": "Choose a profile and section."})
		return
	}
	token, now := identityFrom(r).ID, s.now().UTC()
	if r.Method == http.MethodGet {
		data, err := s.store.CustomFormatPreview(r.Context(), token, profile, id, now)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, data)
		return
	}
	var fields domain.JSONObject
	if e := s.decodeJSON(w, r, &fields, 2048); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	edit := domain.CustomFormatEdit{SectionID: id}
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !resumeFields(fields).exact("revision", "draftRevision", "format", "title", "countsAs", "confirmDrafts") ||
		json.Unmarshal(fields["revision"], &edit.Revision) != nil || !draftRevision.MatchString(edit.Revision) ||
		json.Unmarshal(fields["draftRevision"], &edit.DraftRevision) != nil || !draftRevision.MatchString(edit.DraftRevision) ||
		json.Unmarshal(fields["format"], &edit.Format) != nil || json.Unmarshal(fields["title"], &edit.Title) != nil ||
		json.Unmarshal(fields["countsAs"], &edit.CountsAs) != nil || json.Unmarshal(fields["confirmDrafts"], &edit.ConfirmDrafts) != nil || !edit.ConfirmDrafts {
		s.writeValidationError(w, r, map[string]string{"format": "Check the format and confirm the current draft changes."})
		return
	}
	replay, err := s.store.ChangeCustomFormat(r.Context(), token, profile, keys[0], edit, now)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) customSections(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	profile, id := q.Get("profileId"), q.Get("sectionId")
	detail := r.Method == http.MethodGet && q.Has("sectionId")
	valid := len(q) == 1 || detail && len(q) == 2 && len(q["sectionId"]) == 1 && customID(id)
	if err != nil || !valid || len(q["profileId"]) != 1 || !customID(profile) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile and section."})
		return
	}
	if r.Method == http.MethodGet {
		data := map[string]any{"profileId": profile}
		if detail {
			data["section"], err = s.store.CustomSection(r.Context(), profile, id)
		} else {
			data["sections"], err = s.store.CustomSections(r.Context(), profile)
		}
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, data)
		return
	}
	var raw json.RawMessage
	if e := s.decodeJSON(w, r, &raw, 8<<20); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	var c domain.CustomCommand
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !validCustomCommand(raw, &c) {
		s.writeValidationError(w, r, map[string]string{"action": "Check the section, items and request key."})
		return
	}
	created, replay, err := s.store.ChangeCustomSection(r.Context(), domain.CustomWrite{
		Profile: profile, Token: identityFrom(r).ID, Key: keys[0], Now: s.now().UTC(), Command: c,
	})
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	if created != "" {
		s.writeJSON(w, r, http.StatusOK, map[string]string{"id": created})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
