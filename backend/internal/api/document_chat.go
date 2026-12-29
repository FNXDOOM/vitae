package api

import (
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) documentChat(w http.ResponseWriter, r *http.Request) {
	read := r.Method == http.MethodGet
	if !s.config.Standalone || !s.config.DocumentChat || !read && !s.config.GoDocumentWrites {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	app, profile, before := r.PathValue("id"), q.Get("profileId"), q.Get("before")
	if err != nil || !mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(profile) || len(q["profileId"]) != 1 ||
		len(q) != 1 && !(read && len(q) == 2 && len(q["before"]) == 1 && mobileResourceID.MatchString(before)) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one application and profile."})
		return
	}
	identity, now := identityFrom(r), s.now().UTC()
	if read {
		data, err := s.store.DocumentMessages(r.Context(), identity.ID, profile, app, before, now, s.config.GoDocumentWrites && !identity.ReadOnly)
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
	var message, revision string
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !resumeFields(fields).exact("messageId", "revision", "confirm") || string(fields["confirm"]) != "true" ||
		json.Unmarshal(fields["messageId"], &message) != nil || !mobileResourceID.MatchString(message) || json.Unmarshal(fields["revision"], &revision) != nil || !draftRevision.MatchString(revision) {
		s.writeValidationError(w, r, map[string]string{"messageId": "Confirm one saved reply with its revision and request key."})
		return
	}
	replay, err := s.store.UndoMessage(r.Context(), identity.ID, profile, app, keys[0], message, revision, now)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
