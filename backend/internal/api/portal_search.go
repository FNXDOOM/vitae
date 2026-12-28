package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
)

func (s *Server) portalSearchReady() bool {
	return s.config.Standalone && s.config.GoPortalWorker && s.config.Positions && s.config.PositionSearch && s.portalWorker.Running()
}
func validPortalResult(result jobsearch.SearchResult) bool {
	switch result.Status {
	case "QUEUED", "RUNNING", "DONE", "FAILED":
	default:
		return false
	}
	return result.Found >= 0
}

// handleStandalonePortalSearch handles the native search POST. The
// original status GET and bridge flows continue through their existing route.
func (s *Server) handleStandalonePortalSearch(w http.ResponseWriter, r *http.Request, profile string) bool {
	if r.Method != http.MethodPost || !s.portalSearchReady() {
		return false
	}
	identity := identityFrom(r)
	if identity.ReadOnly || identity.Web {
		w.WriteHeader(http.StatusNotFound)
		return true
	}
	if len(r.Header.Values("Idempotency-Key")) != 1 || !validIdempotencyKey(r.Header.Get("Idempotency-Key")) {
		s.writeValidationError(w, r, map[string]string{"idempotencyKey": "Supply one request key."})
		return true
	}
	var body domain.JSONObject
	if err := s.decodeJSON(w, r, &body, 4096); err != nil {
		s.writeAPIError(w, r, *err)
		return true
	}
	command := jobsearch.Command{TokenID: identity.ID, ProfileID: profile, RequestKey: r.Header.Get("Idempotency-Key")}
	if raw, present := body["previousRequestKey"]; present {
		if !s.config.PortalPages {
			w.WriteHeader(http.StatusNotFound)
			return true
		}
		if len(body) != 1 || json.Unmarshal(raw, &command.PreviousRequestKey) != nil || !validIdempotencyKey(command.PreviousRequestKey) {
			s.writeValidationError(w, r, map[string]string{"previousRequestKey": "Choose one previous search without new filters."})
			return true
		}
	} else {
		q := jobsearch.DefaultQuery()
		fields := map[string]any{"keywords": &q.Keywords, "country": &q.Country, "place": &q.Place, "remoteOnly": &q.RemoteOnly}
		for name, raw := range body {
			if fields[name] == nil || string(raw) == "null" || json.Unmarshal(raw, fields[name]) != nil {
				s.writeValidationError(w, r, map[string]string{"keywords": "Check your search filters."})
				return true
			}
		}
		command.Query = &q
	}
	result, err := s.store.StartPortalSearch(r.Context(), command, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return true
	}
	if !validPortalResult(result) {
		http.Error(w, "Unavailable", http.StatusInternalServerError)
		return true
	}
	if result.Replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	} else {
		s.portalWorker.Wake()
	}
	result.More = result.More && s.config.PortalPages
	s.writeJSON(w, r, http.StatusOK, result)
	return true
}
