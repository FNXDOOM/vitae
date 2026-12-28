package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) handlePositionScore(w http.ResponseWriter, r *http.Request) {
	q, valid := positionQuery(r, false)
	id := r.PathValue("id")
	if valid && mobileResourceID.MatchString(id) && mobileResourceID.MatchString(q.Get("profileId")) && s.handleStandaloneScore(w, r, q.Get("profileId"), id) {
		return
	}
	if !valid || !mobileResourceID.MatchString(id) || !mobileResourceID.MatchString(q.Get("profileId")) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Select a profile and posting."})
		return
	}
	if s.config.Standalone {
		if r.Method != http.MethodGet || identityFrom(r).Web || !s.config.PositionStatus || !s.config.Positions {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		result, err := s.store.PositionScoreStatus(r.Context(), identityFrom(r).ID, q.Get("profileId"), id, s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, result)
		return
	}
	cmd := map[string]any{"profileId": q.Get("profileId"), "positionId": id, "operation": "scoreStatus"}
	if r.Method == "POST" {
		keys := r.Header.Values("Idempotency-Key")
		var body struct {
			Revision time.Time `json:"revision"`
		}
		if e := s.decodeJSON(w, r, &body, 1024); e != nil {
			s.writeAPIError(w, r, *e)
			return
		}
		if len(keys) != 1 || !validIdempotencyKey(keys[0]) || body.Revision.IsZero() || body.Revision.Nanosecond()%1e6 != 0 {
			s.writeValidationError(w, r, map[string]string{"revision": "Choose a current posting and request key."})
			return
		}
		cmd["operation"], cmd["revision"], cmd["idempotencyKey"] = "score", body.Revision.UTC(), keys[0]
	}
	reply, err := s.postMobileInternal(r.Context(), r.Header.Get("Authorization"), auth.MobileSearchPath, cmd)
	if err != nil {
		s.writeInternalError(w, r, err, false)
		return
	}
	var result domain.ScoreStatus
	if reply.status != 200 || json.Unmarshal(reply.body, &result) != nil || (result.Status != "QUEUED" && result.Status != "RUNNING" && result.Status != "DONE" && result.Status != "UNKNOWN") || (result.Status == "DONE") != (result.Score != nil) || result.Score != nil && (*result.Score < 0 || *result.Score > 100) {
		s.writeInternalError(w, r, errRegenerationUnavailable, false)
		return
	}
	if reply.replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	s.writeJSON(w, r, 200, result)
}

func (s *Server) handlePositionSearch(w http.ResponseWriter, r *http.Request) {
	q, valid := positionQuery(r, false)
	if valid && mobileResourceID.MatchString(q.Get("profileId")) && s.handleStandalonePortalSearch(w, r, q.Get("profileId")) {
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	if !valid || !mobileResourceID.MatchString(q.Get("profileId")) || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Select a profile and request key."})
		return
	}
	if s.config.Standalone {
		if r.Method != http.MethodGet || identityFrom(r).Web || !s.config.PositionStatus || !s.config.Positions {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		result, err := s.store.PortalSearchStatus(r.Context(), identityFrom(r).ID, q.Get("profileId"), keys[0], s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		if result.Found < 0 {
			s.writeInternalError(w, r, errRegenerationUnavailable, false)
			return
		}
		result.More = result.More && s.config.PortalPages && !identityFrom(r).ReadOnly && s.portalSearchReady()
		s.writeJSON(w, r, 200, result)
		return
	}
	cmd := map[string]any{"profileId": q.Get("profileId"), "idempotencyKey": keys[0], "operation": "status"}
	if r.Method == "POST" {
		var body struct {
			Keywords   string `json:"keywords"`
			Place      string `json:"place"`
			Country    string `json:"country"`
			RemoteOnly bool   `json:"remoteOnly"`
		}
		if e := s.decodeJSON(w, r, &body, 4096); e != nil {
			s.writeAPIError(w, r, *e)
			return
		}
		keywords, place, country := strings.TrimSpace(body.Keywords), strings.TrimSpace(body.Place), strings.ToLower(strings.TrimSpace(body.Country))
		if keywords == "" || len(utf16.Encode([]rune(keywords))) > 200 || len(utf16.Encode([]rune(place))) > 200 || strings.ContainsAny(place+keywords, "\x00\r\n") || len(country) != 2 || country[0] < 'a' || country[0] > 'z' || country[1] < 'a' || country[1] > 'z' {
			s.writeValidationError(w, r, map[string]string{"keywords": "Enter keywords and a two-letter country code."})
			return
		}
		cmd["operation"], cmd["keywords"], cmd["place"], cmd["country"], cmd["remoteOnly"] = "start", keywords, place, country, body.RemoteOnly
	}
	reply, err := s.postMobileInternal(r.Context(), r.Header.Get("Authorization"), auth.MobileSearchPath, cmd)
	if err != nil {
		s.writeInternalError(w, r, err, false)
		return
	}
	var result struct {
		Status string `json:"status"`
		Found  *int   `json:"found"`
	}
	if reply.status != 200 || json.Unmarshal(reply.body, &result) != nil || result.Found == nil || *result.Found < 0 || (result.Status != "QUEUED" && result.Status != "RUNNING" && result.Status != "DONE" && result.Status != "FAILED") {
		s.writeInternalError(w, r, errRegenerationUnavailable, false)
		return
	}
	if reply.replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	s.writeJSON(w, r, 200, result)
}

func positionQuery(r *http.Request, list bool) (url.Values, bool) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || !validID(q.Get("profileId")) {
		return nil, false
	}
	for key, values := range q {
		if len(values) != 1 {
			return nil, false
		}
		switch key {
		case "profileId":
		case "saved":
			if !list || (values[0] != "true" && values[0] != "false") {
				return nil, false
			}
		case "after":
			if !list || !validID(values[0]) {
				return nil, false
			}
		default:
			return nil, false
		}
	}
	return q, true
}

func (s *Server) handlePositions(w http.ResponseWriter, r *http.Request) {
	if !s.config.Positions {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	q, ok := positionQuery(r, true)
	if !ok {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile and a valid page."})
		return
	}
	items, err := s.store.Positions(r.Context(), q.Get("profileId"), q.Get("after"), q.Get("saved") == "true")
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	var cursor *string
	if len(items) > 20 {
		items = items[:20]
		cursor = &items[19].ID
	}
	s.writeJSON(w, r, 200, map[string]any{"items": items, "nextCursor": cursor})
}

func (s *Server) positionSaved(saved bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Revision string `json:"revision"`
		}
		if err := s.decodeJSON(w, r, &body, 1024); err != nil {
			s.writeAPIError(w, r, *err)
			return
		}
		q, ok := positionQuery(r, false)
		id := r.PathValue("id")
		rev, err := domain.ParseDocumentRevision(body.Revision)
		if !ok || !validID(id) || err != nil {
			s.writeValidationError(w, r, map[string]string{"revision": "Choose a profile and a current posting."})
			return
		}
		if err = s.store.SetPositionSaved(r.Context(), identityFrom(r).ID, q.Get("profileId"), id, rev, s.now().UTC(), saved); err != nil {
			s.storeError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
