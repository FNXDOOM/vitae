package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func (s *Server) composerAllowed(method, action string) bool {
	if !s.config.Standalone {
		return false
	}
	switch action {
	case "posting":
		return method == http.MethodPost && s.config.DocumentChat && s.config.PostingReply
	case "questions":
		if method == http.MethodGet {
			return s.documentLookupReady()
		}
		return method == http.MethodPost && s.config.DocumentChat && s.config.DocumentQuestions && s.documentLookupReady() && s.documentAIReady()
	}
	return false
}

func (s *Server) documentComposer(w http.ResponseWriter, r *http.Request) {
	action := "questions"
	if strings.HasSuffix(r.Pattern, "/posting") {
		action = "posting"
	}
	identity := identityFrom(r)
	if !s.composerAllowed(r.Method, action) || action == "questions" && !s.documentClientAllowed(identity) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	app, profile := r.PathValue("id"), query.Get("profileId")
	keys := r.Header.Values("Idempotency-Key")
	if err != nil || len(query) != 1 || len(query["profileId"]) != 1 || !mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(profile) ||
		len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"request": "Choose one application, profile and request key."})
		return
	}
	scope := domain.DocumentJobScope{ApplicationID: app, ProfileID: profile, TokenID: identity.ID, Kind: store.QuestionScope}
	now := s.now().UTC()
	if r.Method == http.MethodGet {
		result, err := s.store.DocumentAIReceipt(r.Context(), scope, keys[0], now)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, documentAIStatus{JobID: result.JobID, Status: result.Status})
		return
	}
	var fields domain.JSONObject
	if problem := s.decodeJSON(w, r, &fields, 16<<10); problem != nil {
		s.writeAPIError(w, r, *problem)
		return
	}
	var revision, text string
	if !resumeFields(fields).exact("expectedApplicationRevision", "text") || json.Unmarshal(fields["expectedApplicationRevision"], &revision) != nil ||
		json.Unmarshal(fields["text"], &text) != nil || strings.TrimSpace(text) == "" || !validUnitString(text, 2000) {
		s.writeValidationError(w, r, map[string]string{"text": "Send a message of up to 2000 characters with its application revision."})
		return
	}
	if stamp, err := domain.ParseDocumentRevision(revision); err != nil || stamp.Nanosecond()%int(time.Millisecond) != 0 {
		s.writeValidationError(w, r, map[string]string{"expectedApplicationRevision": "Choose a saved application revision."})
		return
	}
	if action == "posting" {
		replay, err := s.store.PostingReply(r.Context(), identity.ID, profile, app, keys[0], revision, text, now)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		if replay {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	s.startDocumentJob(w, r, store.DocumentStartRequest{Scope: scope, Operation: "ask", ExpectedRevision: revision, Request: text, IdempotencyKey: keys[0], Now: now})
}
