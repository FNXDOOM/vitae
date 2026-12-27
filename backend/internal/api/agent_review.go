package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) handleAgentDocuments(w http.ResponseWriter, r *http.Request) {
	q, valid := positionQuery(r, false)
	id := r.PathValue("id")
	if !valid || !mobileResourceID.MatchString(id) || !mobileResourceID.MatchString(q.Get("profileId")) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a draft and profile."})
		return
	}
	result, err := s.store.AgentDocuments(r.Context(), q.Get("profileId"), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	s.writeJSON(w, r, 200, result)
}

func (s *Server) handleAgentCandidates(w http.ResponseWriter, r *http.Request) {
	list := r.Method == http.MethodGet
	q, ok := positionQuery(r, list)
	profile, after := q.Get("profileId"), q.Get("after")
	if !ok || !mobileResourceID.MatchString(profile) || (after != "" && !mobileResourceID.MatchString(after)) || q.Has("saved") {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile and page."})
		return
	}
	if list {
		items, err := s.store.AgentCandidates(r.Context(), profile, after)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		var cursor *string
		if len(items) > 20 {
			items = items[:20]
			cursor = &items[19].CandidateID
		}
		s.writeJSON(w, r, 200, map[string]any{"profileId": profile, "items": items, "nextCursor": cursor})
		return
	}
	var input struct {
		Revision time.Time `json:"revision"`
	}
	if e := s.decodeJSON(w, r, &input, 1024); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	id := r.PathValue("id")
	if !mobileResourceID.MatchString(id) || input.Revision.IsZero() || input.Revision.Nanosecond()%1e6 != 0 || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"revision": "Choose a current candidate and request key."})
		return
	}
	s.agentCommand(w, r, map[string]any{"candidateId": id, "profileId": profile, "revision": input.Revision.UTC().Format("2006-01-02T15:04:05.000Z"), "idempotencyKey": keys[0]})
}

func (s *Server) agentDecisionsReady() bool {
	if s.config.Standalone {
		return s.config.AgentReview && s.config.AgentDocuments && s.config.AgentDecisions
	}
	return s.config.AgentReview && s.config.NextInternalURL != ""
}

func (s *Server) handleAgentDrafts(w http.ResponseWriter, r *http.Request) {
	list := r.Method == http.MethodGet
	if !s.config.AgentReview || (!list && !s.agentDecisionsReady()) {
		w.WriteHeader(404)
		return
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	profile, after := q.Get("profileId"), q.Get("after")
	validPage := list && len(q) == 2 && len(q["after"]) == 1 && mobileResourceID.MatchString(after)
	if err != nil || !mobileResourceID.MatchString(profile) || len(q["profileId"]) != 1 || (len(q) != 1 && !validPage) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile and a valid page."})
		return
	}
	if list {
		items, err := s.store.AgentDrafts(r.Context(), profile, after)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		var cursor *string
		if len(items) > 20 {
			items = items[:20]
			cursor = &items[19].CandidateID
		}
		s.writeJSON(w, r, 200, map[string]any{"profileId": profile, "items": items, "nextCursor": cursor})
		return
	}
	var body struct {
		ApplicationID       string    `json:"applicationId"`
		Decision            string    `json:"decision"`
		Revision            time.Time `json:"revision"`
		ApplicationRevision time.Time `json:"applicationRevision"`
	}
	var raw json.RawMessage
	if e := s.decodeJSON(w, r, &raw, 2048); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	id := r.PathValue("id")
	keys := r.Header.Values("Idempotency-Key")
	if !profileFields(raw).exact("applicationId", "decision", "revision", "applicationRevision") || json.Unmarshal(raw, &body) != nil ||
		!mobileResourceID.MatchString(id) || !mobileResourceID.MatchString(body.ApplicationID) || (body.Decision != "approve" && body.Decision != "dismiss") ||
		body.Revision.IsZero() || body.ApplicationRevision.IsZero() || body.Revision.Nanosecond()%1e6 != 0 || body.ApplicationRevision.Nanosecond()%1e6 != 0 ||
		len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"decision": "Choose a current draft, decision and request key."})
		return
	}
	if s.config.Standalone {
		replay, err := s.store.DecideAgentDraft(r.Context(), identityFrom(r).ID, domain.AgentDecision{
			ProfileID: profile, CandidateID: id, ApplicationID: body.ApplicationID, Decision: body.Decision,
			Revision: body.Revision, ApplicationRevision: body.ApplicationRevision, IdempotencyKey: keys[0],
		}, s.now().UTC())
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
	s.agentCommand(w, r, map[string]any{
		"candidateId": id, "profileId": profile, "applicationId": body.ApplicationID, "decision": body.Decision,
		"revision": body.Revision.UTC(), "applicationRevision": body.ApplicationRevision.UTC(), "idempotencyKey": keys[0],
	})
}

func (s *Server) agentCommand(w http.ResponseWriter, r *http.Request, payload map[string]any) {
	result, err := s.postMobileInternal(r.Context(), r.Header.Get("Authorization"), auth.MobileReviewPath, payload)
	if err != nil {
		s.writeInternalError(w, r, err, false)
		return
	}
	var compact bytes.Buffer
	if result.status != 200 || json.Compact(&compact, result.body) != nil || compact.String() != `{"applied":true}` {
		s.writeInternalError(w, r, errRegenerationUnavailable, false)
		return
	}
	if result.replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(204)
}
