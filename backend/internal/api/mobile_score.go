package api

import (
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func (s *Server) mobileScoreReady() bool {
	return s.config.Standalone && s.config.GoScoreWorker && s.config.PositionScore && s.scoreWorker.Running() && s.scoreWorker.SupportsMobileScoring()
}

func validScoreResponse(result store.ScoreResult) bool {
	if result.Status != "QUEUED" && result.Status != "RUNNING" && result.Status != "DONE" && result.Status != "UNKNOWN" {
		return false
	}
	if (result.Status == "DONE") != (result.Score != nil) {
		return false
	}
	return result.Score == nil || *result.Score >= 0 && *result.Score <= 100
}

func (s *Server) handleStandaloneScore(w http.ResponseWriter, r *http.Request, profile, position string) bool {
	if r.Method != http.MethodPost || !s.mobileScoreReady() {
		return false
	}
	identity := identityFrom(r)
	if identity.ReadOnly || identity.Web {
		w.WriteHeader(http.StatusNotFound)
		return true
	}
	var body struct {
		Revision string `json:"revision"`
	}
	if problem := s.decodeJSON(w, r, &body, 1024); problem != nil {
		s.writeAPIError(w, r, *problem)
		return true
	}
	if _, err := domain.ParseDocumentRevision(body.Revision); err != nil || len(r.Header.Values("Idempotency-Key")) != 1 || !validIdempotencyKey(r.Header.Get("Idempotency-Key")) {
		s.writeValidationError(w, r, map[string]string{"revision": "Choose a current posting and request key."})
		return true
	}
	result, err := s.store.StartMobilePositionScore(r.Context(), store.MobileScoreCommand{TokenID: identity.ID, ProfileID: profile, PositionID: position, Revision: body.Revision, RequestKey: r.Header.Get("Idempotency-Key")}, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return true
	}
	if result.Replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	} else {
		s.scoreWorker.Wake()
	}
	if !validScoreResponse(result) {
		http.Error(w, "Unavailable", http.StatusInternalServerError)
		return true
	}
	s.writeJSON(w, r, http.StatusOK, result)
	return true
}
