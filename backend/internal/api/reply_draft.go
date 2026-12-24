package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
)

var draftRevision = regexp.MustCompile(`^[a-f0-9]{64}$`)

type draftUpdate struct {
	EmailID  string  `json:"emailId"`
	Revision string  `json:"revision"`
	Body     *string `json:"body"`
}

func (s *Server) replyDraft(w http.ResponseWriter, r *http.Request) {
	app, profile, fields := documentScopeFields(r)
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["profileId"]) != 1 || query.Get("profileId") != profile {
		fields["profileId"] = "Choose one profile."
	}
	payload := map[string]any{"operation": "open", "applicationId": app, "profileId": profile}
	if r.Method == http.MethodPost {
		var input draftUpdate
		if problem := s.decodeJSON(w, r, &input, 64<<10); problem != nil {
			s.writeAPIError(w, r, *problem)
			return
		}
		if !validID(input.EmailID) || !draftRevision.MatchString(input.Revision) {
			fields["revision"] = "Open the latest reply."
		}
		if input.Body == nil || !validUnitString(*input.Body, 20000) || strings.ContainsRune(*input.Body, 0) {
			fields["body"] = "Enter up to 20,000 characters."
		}
		payload["operation"], payload["emailId"], payload["revision"], payload["body"] = "save", input.EmailID, input.Revision, input.Body
	}
	if len(fields) > 0 {
		s.writeValidationError(w, r, fields)
		return
	}
	reply, err := s.postMobileInternal(r.Context(), r.Header.Get("Authorization"), auth.MobileDraftPath, payload)
	if err != nil {
		s.replyDraftError(w, r, err)
		return
	}
	var shape map[string]json.RawMessage
	if reply.status == 200 && !reply.replayed && json.Unmarshal(reply.body, &shape) == nil && len(shape) == 1 {
		if r.Method == http.MethodPost && string(shape["applied"]) == "true" {
			s.writeJSON(w, r, 200, map[string]bool{"applied": true})
			return
		}
		if r.Method == http.MethodGet && shape["draft"] != nil {
			var data struct {
				Draft *struct {
					draftUpdate
					Subject string `json:"subject"`
					From    string `json:"from"`
				} `json:"draft"`
			}
			decoder := json.NewDecoder(bytes.NewReader(reply.body))
			decoder.DisallowUnknownFields()
			if decoder.Decode(&data) == nil {
				d := data.Draft
				if d == nil || validID(d.EmailID) && draftRevision.MatchString(d.Revision) && d.Body != nil && validUnitString(*d.Body, 20000) {
					s.writeJSON(w, r, 200, data)
					return
				}
			}
		}
	}
	s.replyDraftError(w, r, errRegenerationUnavailable)
}

func (s *Server) replyDraftError(w http.ResponseWriter, r *http.Request, err error) {
	if rejected, ok := err.(*regenerationInternalStatusError); ok {
		switch rejected.status {
		case 400, 401, 403, 404, 409:
			s.writeInternalError(w, r, err, false)
			return
		case 413:
			s.writeAPIError(w, r, apiError{status: 413, code: "draft_too_large", message: "Shorten the reply draft."})
			return
		}
	}
	s.writeAPIError(w, r, apiError{status: 502, code: "backend_unavailable", message: "Reopen the reply to check its latest saved text."})
}
