package api

import (
	"net/http"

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
	var body struct {
		Keywords   *string `json:"keywords"`
		Place      *string `json:"place"`
		Country    *string `json:"country"`
		RemoteOnly *bool   `json:"remoteOnly"`
		Previous   *string `json:"previousRequestKey"`
	}
	if err := s.decodeJSON(w, r, &body, 4096); err != nil {
		s.writeAPIError(w, r, *err)
		return true
	}
	command := jobsearch.Command{TokenID: identity.ID, ProfileID: profile, RequestKey: r.Header.Get("Idempotency-Key")}
	if body.Previous != nil {
		if !s.config.PortalPages {
			w.WriteHeader(http.StatusNotFound)
			return true
		}
		if !validIdempotencyKey(*body.Previous) || body.Keywords != nil || body.Place != nil || body.Country != nil || body.RemoteOnly != nil {
			s.writeValidationError(w, r, map[string]string{"previousRequestKey": "Choose one previous search without new filters."})
			return true
		}
		command.PreviousRequestKey = *body.Previous
	} else {
		if body.Keywords == nil || body.Country == nil {
			s.writeValidationError(w, r, map[string]string{"keywords": "Enter keywords and a two-letter country code."})
			return true
		}
		q := jobsearch.DefaultQuery()
		q.Keywords, q.Country = *body.Keywords, *body.Country
		if body.Place != nil {
			q.Place = *body.Place
		}
		if body.RemoteOnly != nil {
			q.RemoteOnly = *body.RemoteOnly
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
