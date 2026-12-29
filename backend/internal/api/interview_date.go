package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

var interviewStamp = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d{1,3})?Z$`)

func (s *Server) interviewDate(w http.ResponseWriter, r *http.Request) {
	q, ok := positionQuery(r, false)
	app, profile := r.PathValue("id"), q.Get("profileId")
	keys := r.Header.Values("Idempotency-Key")
	if !ok || !mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(profile) || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile, application and request key."})
		return
	}
	var fields domain.JSONObject
	if e := s.decodeJSON(w, r, &fields, 2048); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	stamp := func(name string) (*time.Time, bool) {
		raw := fields[name]
		if string(raw) == "null" && name != "revision" {
			return nil, true
		}
		var value string
		if json.Unmarshal(raw, &value) != nil || !interviewStamp.MatchString(value) {
			return nil, false
		}
		at, err := domain.ParseDocumentRevision(value)
		return &at, err == nil && at.Year() > 0 && !at.IsZero()
	}
	revision, revOK := stamp("revision")
	previous, previousOK := stamp("previous")
	at, atOK := stamp("at")
	if len(fields) != 3 || !revOK || !previousOK || !atOK {
		s.writeValidationError(w, r, map[string]string{"at": "Supply the current revision, previous date and new date in UTC."})
		return
	}
	change := domain.InterviewDateChange{Revision: *revision, Previous: previous, At: at}
	replay, err := s.store.SetInterviewDate(r.Context(), identityFrom(r).ID, profile, app, keys[0], change, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
