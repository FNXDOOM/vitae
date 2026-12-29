package api

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func (s *Server) handleStandaloneDocumentAI(w http.ResponseWriter, r *http.Request, app, profile string, kind domain.DocumentKind, input documentAIInput) {
	identity := identityFrom(r)
	scope := domain.DocumentJobScope{ApplicationID: app, ProfileID: profile, Kind: kind, TokenID: identity.ID, JobID: r.PathValue("jobId")}
	if r.Method == http.MethodGet {
		if scope.JobID == "" {
			result, err := s.store.DocumentAIReceipt(r.Context(), scope, r.Header.Get("Idempotency-Key"), s.now().UTC())
			if err != nil {
				s.storeError(w, r, err)
				return
			}
			s.writeJSON(w, r, http.StatusOK, documentAIStatus{JobID: result.JobID, Status: result.Status})
			return
		}
		status, err := s.store.DocumentAIStatus(r.Context(), scope, s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, documentAIStatus{JobID: scope.JobID, Status: status})
		return
	}
	if s.documentWorker == nil || s.config.IndependentDocumentAI == false || identity.ReadOnly {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	start := store.DocumentStartRequest{Scope: scope, ExpectedRevision: input.ExpectedApplicationRevision,
		Operation: input.Operation, IdempotencyKey: keys[0], Now: s.now().UTC()}
	if input.Request != nil {
		start.Request = *input.Request
	}
	if input.Operation == "refine" || input.Operation == "refineUnit" {
		start.Operation = "refine"
		start.TargetUnitID = input.TargetUnitID
	}
	if start.Operation == "refine" || start.Operation == "writeEmail" && string(input.Original) != "null" {
		var original struct{ ID, Revision string }
		if json.Unmarshal(input.Original, &original) != nil {
			s.writeValidationError(w, r, map[string]string{"original": "Choose a saved document."})
			return
		}
		start.Original = &store.DocumentOriginal{ID: original.ID, Revision: original.Revision}
	}
	s.startDocumentJob(w, r, start)
}

func (s *Server) startDocumentJob(w http.ResponseWriter, r *http.Request, start store.DocumentStartRequest) {
	result, err := s.store.StartDocumentJob(r.Context(), start)
	if errors.Is(err, store.ErrDocumentReplayExpired) {
		w.WriteHeader(http.StatusGone)
		return
	}
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	status := result.Status
	if result.Replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	} else {
		// StartDocumentJob has already committed the durable receipt/job/attempt.
		s.documentWorker.Wake()
	}
	if status == "" {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	code := http.StatusAccepted
	if result.Replayed {
		code = http.StatusOK
	}
	s.writeJSON(w, r, code, documentAIStatus{JobID: result.JobID, Status: status})
}
