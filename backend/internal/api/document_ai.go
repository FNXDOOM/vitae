package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) documentAIReady() bool {
	return !s.config.Standalone && s.config.GoDocumentAI && s.config.NextInternalURL != "" ||
		s.config.Standalone && s.config.IndependentDocumentAI && s.documentWorker.Running()
}

func (s *Server) documentAIAllowed(method string) bool {
	return s.documentAIReady() || (method == http.MethodGet && s.config.Standalone && s.config.DocumentAIStatus)
}

func (s *Server) documentLookupReady() bool {
	return s.config.Standalone && s.config.DocumentAILookup && s.documentAIAllowed(http.MethodGet)
}

func (s *Server) documentClientAllowed(identity domain.Identity) bool {
	return !identity.Web || s.config.WebDocumentAI && s.config.FlutterDir != "" && s.documentLookupReady()
}

func (s *Server) emailRefinementReady() bool {
	return s.config.EmailRefinement && s.config.DocumentChat && s.documentLookupReady()
}

func (s *Server) emailWritingReady() bool {
	return s.config.EmailWriting && s.documentLookupReady()
}

type documentAIInput struct {
	Operation                   string          `json:"operation"`
	ExpectedApplicationRevision string          `json:"expectedApplicationRevision"`
	Original                    json.RawMessage `json:"original"`
	Request                     *string         `json:"request"`
	TargetUnitID                string          `json:"targetUnitId,omitempty"`
}

// Reject ambiguous fields before deciding whether the request may change a
// whole document. An empty or mistyped target must never broaden the edit.
func (input *documentAIInput) UnmarshalJSON(raw []byte) error {
	var fields domain.JSONObject
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	for key := range fields {
		switch key {
		case "operation", "expectedApplicationRevision", "original", "request", "targetUnitId":
		default:
			return errors.New("unknown document command field")
		}
	}
	type plain documentAIInput
	if err := json.Unmarshal(raw, (*plain)(input)); err != nil {
		return err
	}
	if (fields["targetUnitId"] != nil) != (input.Operation == "refineUnit") {
		return errors.New("document command and target disagree")
	}
	if input.Operation == "writeEmail" && fields["request"] != nil {
		return errors.New("email writing does not accept instructions")
	}
	return nil
}

type documentAIStatus struct {
	JobID  string `json:"jobId"`
	Status string `json:"status"`
}

func (s *Server) handleDocumentAI(w http.ResponseWriter, r *http.Request) {
	if !s.documentAIAllowed(r.Method) || !s.documentClientAllowed(identityFrom(r)) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	app, profile, fields := documentScopeFields(r)
	kind := documentRequestKind(r, fields)
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query) != 1 || len(query["profileId"]) != 1 {
		fields["profileId"] = "Choose one profile."
	}
	if kind == domain.DocumentKindEmail && !s.emailRefinementReady() && !s.emailWritingReady() {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	command := map[string]any{"applicationId": app, "profileId": profile, "kind": kind}
	job := r.PathValue("jobId")
	var input documentAIInput
	if r.Method == http.MethodPost {
		if problem := s.decodeJSON(w, r, &input, 64*1024); problem != nil {
			s.writeAPIError(w, r, *problem)
			return
		}
		keys := r.Header.Values("Idempotency-Key")
		if len(keys) != 1 || !validIdempotencyKey(keys[0]) {
			fields["idempotencyKey"] = "Send one valid idempotency key."
		}
		revision, err := domain.ParseDocumentRevision(input.ExpectedApplicationRevision)
		if err != nil || revision.Nanosecond()%1000000 != 0 {
			fields["expectedApplicationRevision"] = "Choose a valid application revision."
		}
		command["expectedApplicationRevision"] = revision
		command["idempotencyKey"] = r.Header.Get("Idempotency-Key")
		command["operation"] = input.Operation
		command["original"] = input.Original
		switch input.Operation {
		case "generate":
			if string(input.Original) != "null" || input.Request != nil || kind == domain.DocumentKindEmail {
				fields["original"] = "Generation requires a missing resume or cover letter."
			}
		case "refine", "refineUnit", "writeEmail":
			if input.Operation == "writeEmail" {
				if kind != domain.DocumentKindEmail || !s.emailWritingReady() {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if string(input.Original) == "null" {
					break
				}
			} else if kind == domain.DocumentKindEmail && !s.emailRefinementReady() {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if input.Operation == "refineUnit" {
				if !s.config.Standalone || !s.config.TargetedRefinement || !s.config.DocumentChat {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				eligible := regenerationUnitEligible(kind, input.TargetUnitID)
				if kind == domain.DocumentKindEmail {
					eligible = input.TargetUnitID == "subject" || input.TargetUnitID == "body"
				}
				if !validRegenerationUnitID(input.TargetUnitID) || !eligible {
					fields["targetUnitId"] = "Choose one editable part."
				}
			}
			var original domain.JSONObject
			var id, docRevision string
			if json.Unmarshal(input.Original, &original) != nil || len(original) != 2 || json.Unmarshal(original["id"], &id) != nil || !validID(id) || json.Unmarshal(original["revision"], &docRevision) != nil {
				fields["original"] = "Choose a saved document."
			}
			docRev, err := domain.ParseDocumentRevision(docRevision)
			if err != nil || docRev.Nanosecond()%1000000 != 0 {
				fields["original"] = "Choose a valid document revision."
			}
			if input.Operation != "writeEmail" && (input.Request == nil || strings.TrimSpace(*input.Request) == "" || !validUnitString(*input.Request, 2000)) {
				fields["request"] = "Describe the change in at most 2000 characters."
			}
			command["request"] = input.Request
		default:
			fields["operation"] = "Choose generation or refinement."
		}
	} else if job == "" {
		if !s.documentLookupReady() {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		keys := r.Header.Values("Idempotency-Key")
		if len(keys) != 1 || !validIdempotencyKey(keys[0]) {
			fields["idempotencyKey"] = "Send one valid idempotency key."
		}
	} else {
		if !validID(job) {
			fields["jobId"] = "Choose a job."
		}
		command["operation"], command["jobId"] = "status", job
	}
	if len(fields) > 0 {
		s.writeValidationError(w, r, fields)
		return
	}
	if s.config.Standalone {
		s.handleStandaloneDocumentAI(w, r, app, profile, kind, input)
		return
	}
	reply, err := s.postMobileInternal(r.Context(), r.Header.Get("Authorization"), auth.MobileAIPath, command)
	if err != nil {
		s.writeInternalError(w, r, err, true)
		return
	}
	var out documentAIStatus
	var shape map[string]json.RawMessage
	if json.Unmarshal(reply.body, &shape) != nil || len(shape) != 2 || shape["jobId"] == nil || shape["status"] == nil ||
		json.Unmarshal(reply.body, &out) != nil || !validID(out.JobID) ||
		(job != "" && (job != out.JobID || reply.replayed || reply.status != 200)) ||
		(job == "" && !((reply.status == 202 && !reply.replayed) || (reply.status == 200 && reply.replayed))) {
		s.writeInternalError(w, r, errRegenerationUnavailable, true)
		return
	}
	switch out.Status {
	case "QUEUED", "RUNNING", "DONE", "FAILED", "UNKNOWN":
	default:
		s.writeInternalError(w, r, errRegenerationUnavailable, true)
		return
	}
	if reply.replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	s.writeJSON(w, r, reply.status, out)
}
