package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
)

type gmailReview struct {
	Account      string    `json:"account"`
	To           string    `json:"to"`
	Subject      string    `json:"subject"`
	Body         string    `json:"body"`
	Confirmation string    `json:"confirmation"`
	Receipt      string    `json:"receipt"`
	Attachments  *[]string `json:"attachments,omitempty"`
}

func (s *Server) gmailReply(w http.ResponseWriter, r *http.Request) {
	s.gmailCommand(w, r, false)
}

func (s *Server) gmailDelivery(w http.ResponseWriter, r *http.Request) {
	s.gmailCommand(w, r, true)
}

func (s *Server) gmailCommand(w http.ResponseWriter, r *http.Request, delivery bool) {
	app, profile, fields := documentScopeFields(r)
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["profileId"]) != 1 || query.Get("profileId") != profile {
		fields["profileId"] = "Choose one profile."
	}
	payload := map[string]string{"applicationId": app, "profileId": profile}
	status := r.Method == http.MethodGet
	if s.config.Standalone && (!status || !s.config.GmailStatus || !s.config.GmailRead || identityFrom(r).Web) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	review := false
	if status {
		if !mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(profile) {
			fields["profileId"] = "Choose a valid profile and application."
		}
		receipt := r.PathValue("receipt")
		if !draftRevision.MatchString(receipt) {
			fields["receipt"] = "Invalid receipt."
		}
		payload["operation"], payload["receipt"] = "status", receipt
		if delivery {
			payload["operation"] = "deliveryStatus"
		}
	} else {
		var input struct {
			Kind         string          `json:"kind"`
			EmailID      string          `json:"emailId"`
			Revision     string          `json:"revision"`
			Confirmation json.RawMessage `json:"confirmation"`
		}
		if problem := s.decodeJSON(w, r, &input, 4096); problem != nil {
			s.writeAPIError(w, r, *problem)
			return
		}
		if delivery {
			if input.EmailID != "" || input.Revision != "" || (input.Kind != "application" && input.Kind != "follow-up") {
				fields["kind"] = "Choose a saved email or follow-up."
			}
			payload["operation"], payload["kind"] = "delivery", input.Kind
		} else {
			if input.Kind != "" || !validID(input.EmailID) || !draftRevision.MatchString(input.Revision) {
				fields["revision"] = "Open the latest saved draft."
			}
			payload["operation"], payload["emailId"], payload["revision"] = "reply", input.EmailID, input.Revision
		}
		review = input.Confirmation == nil
		if !review {
			var proof string
			if json.Unmarshal(input.Confirmation, &proof) != nil || !interviewProof.MatchString(proof) {
				fields["confirmation"] = "Review the reply again."
			}
			payload["confirmation"] = proof
		}
	}
	if len(fields) > 0 {
		s.writeValidationError(w, r, fields)
		return
	}
	if s.config.Standalone {
		sent, err := s.store.MailSent(r.Context(), identityFrom(r).ID, profile, app, payload["receipt"], delivery, s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		result := "UNKNOWN"
		if sent {
			result = "SENT"
		}
		s.writeJSON(w, r, 200, map[string]string{"status": result})
		return
	}
	reply, err := s.postMobileInternal(r.Context(), r.Header.Get("Authorization"), auth.MobileReplyPath, payload)
	if rejected, ok := err.(*regenerationInternalStatusError); ok && rejected.status != 413 {
		s.writeReadError(w, r, err)
		return
	}
	if err == nil && reply.status == 200 && !reply.replayed && json.Valid(reply.body) {
		decoder := json.NewDecoder(bytes.NewReader(reply.body))
		decoder.DisallowUnknownFields()
		if review {
			var data gmailReview
			if decoder.Decode(&data) == nil && delivery == (data.Attachments != nil) && (data.Attachments == nil || len(*data.Attachments) <= 2) && data.Account != "" && data.To != "" && data.Subject != "" &&
				data.Body != "" && validUnitString(data.Body, 20000) && interviewProof.MatchString(data.Confirmation) && draftRevision.MatchString(data.Receipt) {
				s.writeJSON(w, r, 200, data)
				return
			}
		} else {
			var data struct {
				Status string `json:"status"`
			}
			if decoder.Decode(&data) == nil && (data.Status == "SENT" || status && data.Status == "UNKNOWN") {
				s.writeJSON(w, r, 200, data)
				return
			}
		}
	}
	s.writeAPIError(w, r, apiError{status: 502, code: "reply_unconfirmed", message: "Check Gmail Sent before taking further action."})
}
