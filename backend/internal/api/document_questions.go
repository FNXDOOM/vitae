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
	case "changes":
		return s.config.DocumentSetRefinement && s.emailRefinementReady() && s.documentWritesReady() &&
			(method == http.MethodGet || method == http.MethodPost && s.documentAIReady())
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
	action := r.Pattern[strings.LastIndexByte(r.Pattern, '/')+1:]
	identity := identityFrom(r)
	if !s.composerAllowed(r.Method, action) || action != "posting" && !s.documentClientAllowed(identity) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.composerRequest(w, r, action)
}

func (s *Server) requirementsAllowed(method string) bool {
	return s.config.Requirements && s.config.Activity && s.documentLookupReady() && (method == http.MethodGet || method == http.MethodPost && s.documentAIReady())
}

func (s *Server) requirementsCheck(w http.ResponseWriter, r *http.Request) {
	if !s.requirementsAllowed(r.Method) || !s.documentClientAllowed(identityFrom(r)) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.composerRequest(w, r, "requirements-check")
}

func (s *Server) messageWritingAllowed(method string) bool {
	return s.config.Standalone && s.config.MessageDrafts && s.config.MessageWriting && s.documentLookupReady() && (method == http.MethodGet || method == http.MethodPost && s.documentAIReady())
}

func (s *Server) messageWriting(w http.ResponseWriter, r *http.Request) {
	if !s.messageWritingAllowed(r.Method) || !s.documentClientAllowed(identityFrom(r)) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.composerRequest(w, r, "message-writing")
}

func (s *Server) preparationAllowed(method string) bool {
	return s.config.InterviewPreparation && s.config.Activity && s.config.InterviewPrep && s.documentLookupReady() &&
		(method == http.MethodGet || method == http.MethodPost && s.documentAIReady())
}

func (s *Server) interviewPreparation(w http.ResponseWriter, r *http.Request) {
	if !s.preparationAllowed(r.Method) || !s.documentClientAllowed(identityFrom(r)) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.composerRequest(w, r, "interview-preparation")
}

func (s *Server) composerRequest(w http.ResponseWriter, r *http.Request, action string) {
	identity := identityFrom(r)
	query, err := url.ParseQuery(r.URL.RawQuery)
	app, profile := r.PathValue("id"), query.Get("profileId")
	keys := r.Header.Values("Idempotency-Key")
	if err != nil || len(query) != 1 || len(query["profileId"]) != 1 || !mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(profile) ||
		len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"request": "Choose one application, profile and request key."})
		return
	}
	scope := domain.DocumentJobScope{ApplicationID: app, ProfileID: profile, TokenID: identity.ID, Kind: store.QuestionScope}
	if action == "requirements-check" {
		scope.Kind = store.RequirementsScope
	} else if action == "changes" {
		scope.Kind = store.DocumentSetScope
	} else if action == "interview-preparation" {
		scope.Kind = store.InterviewScope
	} else if action == "message-writing" {
		scope.Kind = store.MessageScope
	}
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
	if action == "requirements-check" {
		if len(fields) != 2 || string(fields["confirm"]) != "true" || json.Unmarshal(fields["expectedApplicationRevision"], &revision) != nil {
			s.writeValidationError(w, r, map[string]string{"requirements": "Confirm the application revision and current profile check."})
			return
		}
		s.startDocumentJob(w, r, store.DocumentStartRequest{Scope: scope, Operation: string(store.CheckRequirements), ExpectedRevision: revision, IdempotencyKey: keys[0], Now: now})
		return
	}
	if action == "message-writing" {
		var cmd store.MessageCommand
		draft := fields["draftRevision"]
		if len(fields) != 4 || string(fields["confirm"]) != "true" || json.Unmarshal(fields["expectedApplicationRevision"], &revision) != nil || json.Unmarshal(fields["kind"], &cmd.Kind) != nil ||
			string(draft) != "null" && (json.Unmarshal(draft, &cmd.Revision) != nil || !draftRevision.MatchString(cmd.Revision)) {
			s.writeValidationError(w, r, map[string]string{"message": "Confirm the application, message type and current draft."})
			return
		}
		s.startDocumentJob(w, r, store.DocumentStartRequest{Scope: scope, Operation: string(store.WriteMessage), ExpectedRevision: revision, Message: &cmd, IdempotencyKey: keys[0], Now: now})
		return
	}
	if action == "interview-preparation" {
		var round *store.DocumentOriginal
		raw := fields["round"]
		if len(fields) != 3 || len(raw) == 0 || string(fields["confirm"]) != "true" ||
			json.Unmarshal(fields["expectedApplicationRevision"], &revision) != nil ||
			string(raw) != "null" && (!profileFields(raw).exact("id", "revision") || json.Unmarshal(raw, &round) != nil || round == nil || !validID(round.ID)) {
			s.writeValidationError(w, r, map[string]string{"round": "Confirm the latest interview round and application revision."})
			return
		}
		s.startDocumentJob(w, r, store.DocumentStartRequest{Scope: scope, Operation: string(store.PrepareInterview), ExpectedRevision: revision, Original: round, IdempotencyKey: keys[0], Now: now})
		return
	}
	var originals store.DocumentSet
	if action == "changes" {
		var docs domain.JSONObject
		if string(fields["confirm"]) != "true" || json.Unmarshal(fields["originals"], &docs) != nil || len(docs) < 2 || len(docs) > 3 {
			s.writeValidationError(w, r, map[string]string{"originals": "Confirm two or three saved documents."})
			return
		}
		originals = make(store.DocumentSet, len(docs))
		for name, raw := range docs {
			kind, err := domain.ParseDocumentKind(name)
			var doc store.DocumentOriginal
			if err != nil || string(kind) != name || !profileFields(raw).exact("id", "revision") || json.Unmarshal(raw, &doc) != nil || !validID(doc.ID) {
				s.writeValidationError(w, r, map[string]string{"originals": "Choose saved documents with their revisions."})
				return
			}
			originals[kind] = doc
		}
		delete(fields, "confirm")
		delete(fields, "originals")
	}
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
	operation := "ask"
	if action == "changes" {
		operation = string(store.DocumentRefineSet)
	}
	s.startDocumentJob(w, r, store.DocumentStartRequest{Scope: scope, Operation: operation, Originals: originals, ExpectedRevision: revision, Request: text, IdempotencyKey: keys[0], Now: now})
}
