package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

var interviewProof = regexp.MustCompile(`^[0-9]{13}\.[a-f0-9]{64}$`)

type interviewReview struct {
	Account      string `json:"account"`
	Calendar     string `json:"calendar"`
	Summary      string `json:"summary"`
	Minutes      int    `json:"minutes"`
	Confirmation string `json:"confirmation"`
}

func (s *Server) scheduleInterview(w http.ResponseWriter, r *http.Request) {
	s.interviewCommand(w, r, false)
}

func (s *Server) changeInterview(w http.ResponseWriter, r *http.Request) {
	s.interviewCommand(w, r, true)
}

func (s *Server) interviewCommand(w http.ResponseWriter, r *http.Request, change bool) {
	app, profile, fields := documentScopeFields(r)
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["profileId"]) != 1 || query.Get("profileId") != profile {
		fields["profileId"] = "Choose one profile."
	}
	var input struct {
		Revision     string          `json:"revision"`
		Start        string          `json:"start"`
		Confirmation json.RawMessage `json:"confirmation"`
		Operation    json.RawMessage `json:"operation"`
		Previous     json.RawMessage `json:"previous"`
	}
	if problem := s.decodeJSON(w, r, &input, 4096); problem != nil {
		s.writeAPIError(w, r, *problem)
		return
	}
	if revision, err := domain.ParseDocumentRevision(input.Revision); err != nil || revision.Nanosecond()%1000000 != 0 {
		fields["revision"] = "Refresh the application."
	}
	if _, err := time.Parse("2006-01-02T15:04:00.000Z", input.Start); err != nil {
		fields["start"] = "Choose a UTC time at the start of a minute."
	}
	payload := map[string]any{"applicationId": app, "profileId": profile, "revision": input.Revision, "start": input.Start}
	if change {
		var operation, previous string
		if json.Unmarshal(input.Operation, &operation) != nil || (operation != "move" && operation != "delete") {
			fields["operation"] = "Choose move or delete."
		}
		if json.Unmarshal(input.Previous, &previous) != nil || (operation == "delete") != (previous == input.Start) {
			fields["previous"] = "Check the current interview time."
		}
		if _, err := time.Parse("2006-01-02T15:04:00.000Z", previous); err != nil {
			fields["previous"] = "Send the current UTC minute."
		}
		payload["operation"], payload["previous"] = operation, previous
	} else if input.Operation != nil || input.Previous != nil {
		fields["operation"] = "Use the interview change endpoint."
	}
	if input.Confirmation != nil {
		var proof string
		if json.Unmarshal(input.Confirmation, &proof) != nil || !interviewProof.MatchString(proof) {
			fields["confirmation"] = "Review the interview again."
		}
		payload["confirmation"] = proof
	}
	if len(fields) > 0 {
		s.writeValidationError(w, r, fields)
		return
	}
	reply, err := s.postMobileInternal(r.Context(), r.Header.Get("Authorization"), auth.MobileInterviewPath, payload)
	if err != nil {
		if rejected, ok := err.(*regenerationInternalStatusError); ok && rejected.status != 413 {
			s.writeReadError(w, r, err)
			return
		}
	} else if reply.status == 200 && !reply.replayed {
		if input.Confirmation == nil {
			var review interviewReview
			decoder := json.NewDecoder(bytes.NewReader(reply.body))
			decoder.DisallowUnknownFields()
			if json.Valid(reply.body) && decoder.Decode(&review) == nil && interviewProof.MatchString(review.Confirmation) &&
				review.Account != "" && review.Calendar != "" && review.Summary != "" && review.Minutes > 0 && review.Minutes <= 1440 {
				s.writeJSON(w, r, 200, review)
				return
			}
		} else if bytes.Equal(bytes.TrimSpace(reply.body), []byte(`{"applied":true}`)) {
			s.writeJSON(w, r, 200, map[string]bool{"applied": true})
			return
		}
	}
	s.writeAPIError(w, r, apiError{status: 502, code: "calendar_unconfirmed", message: "Check Vitae and Google Calendar before scheduling again."})
}
