package api

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) handleEditDetails(w http.ResponseWriter, r *http.Request) {
	if !s.config.ApplicationDetails {
		w.WriteHeader(404)
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	app, profile := r.PathValue("id"), query.Get("profileId")
	keys := r.Header.Values("Idempotency-Key")
	if err != nil || len(query) != 1 || len(query["profileId"]) != 1 || !validID(profile) || !validID(app) || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose an application, profile and request key."})
		return
	}
	var input struct {
		Revision time.Time          `json:"revision"`
		Changes  map[string]*string `json:"changes"`
	}
	if e := s.decodeJSON(w, r, &input, 32<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	edit := domain.DetailEdit{Revision: input.Revision.UTC(), Changes: map[string]string{}}
	fields := map[string]string{}
	if input.Revision.IsZero() || len(input.Changes) == 0 {
		fields["changes"] = "Supply the current revision and at least one field."
	}
	for name, value := range input.Changes {
		if value == nil || strings.ContainsRune(*value, 0) {
			fields["changes"] = "Use text or an empty string to clear a field."
			continue
		}
		text := strings.TrimSpace(*value)
		switch name {
		case "company", "role", "location", "mode", "salary":
			validateLength(fields, name, text, 200)
		case "postingUrl":
			if text != "" {
				link, err := normalizePostingLink(text)
				u, parseErr := url.Parse(link)
				if err != nil || parseErr != nil || u.Hostname() == "" || u.User != nil || strings.Contains(text, `\`) {
					fields[name] = "Use an HTTP or HTTPS address without credentials."
				}
				text = link
				validateLength(fields, name, text, 2000)
			}
		case "deadline":
			if text != "" {
				day, err := time.Parse("2006-01-02", text)
				if err != nil || day.Year() < 1 {
					fields[name] = "Use a valid YYYY-MM-DD date."
				}
			}
		default:
			fields["changes"] = "Unknown application field."
		}
		edit.Changes[name] = text
	}
	if len(fields) > 0 {
		s.writeValidationError(w, r, fields)
		return
	}
	replay, err := s.store.EditDetails(r.Context(), identityFrom(r).ID, profile, app, keys[0], edit, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
