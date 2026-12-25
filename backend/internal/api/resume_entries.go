package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type resumeFields map[string]json.RawMessage

// Allow empty strings and false values, but never silently clear fields
// that a client omitted. Check nullable dates separately before calling.
func (f resumeFields) exact(names ...string) bool {
	if len(f) != len(names) {
		return false
	}
	for _, name := range names {
		if value, ok := f[name]; !ok || string(value) == "null" {
			return false
		}
	}
	return true
}

func (fields resumeFields) command(kind domain.EntryKind) (domain.ResumeEntryCommand, bool) {
	var c domain.ResumeEntryCommand
	if json.Unmarshal(fields["action"], &c.Action) != nil {
		return c, false
	}
	switch c.Action {
	case "CREATE":
		return c, len(fields) == 1
	case "REORDER":
		if len(fields) != 3 || json.Unmarshal(fields["ids"], &c.IDs) != nil ||
			json.Unmarshal(fields["previousIds"], &c.PreviousIDs) != nil {
			return c, false
		}
		for _, list := range [][]string{c.IDs, c.PreviousIDs} {
			if list == nil {
				return c, false
			}
			for _, id := range list {
				if !validID(id) {
					return c, false
				}
			}
		}
		return c, true
	case "SAVE", "REMOVE", "RESTORE":
		if len(fields) != 2 {
			return c, false
		}
		var ok bool
		c.Entry, ok = decodeResumeEntry(kind, fields["entry"])
		return c, ok
	default:
		return c, false
	}
}

func decodeResumeEntry(kind domain.EntryKind, raw json.RawMessage) (*domain.ResumeEntry, bool) {
	var fields resumeFields
	if json.Unmarshal(raw, &fields) != nil {
		return nil, false
	}
	required := []string{"id", "revision", "link", "onResumes"}
	if kind == domain.Certifications {
		required = append(required, "name", "issuer", "credentialId")
		for _, date := range []string{"year", "month", "expiryYear", "expiryMonth"} {
			if _, ok := fields[date]; !ok {
				return nil, false
			}
			delete(fields, date)
		}
	} else {
		required = append(required, "citation")
	}
	if !fields.exact(required...) {
		return nil, false
	}
	var entry domain.ResumeEntry
	if json.Unmarshal(raw, &entry) != nil || !validID(entry.ID) || entry.Revision.IsZero() {
		return nil, false
	}
	entry.Revision = entry.Revision.UTC()
	return &entry, true
}

func (s *Server) resumeEntries(kind domain.EntryKind) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		get := r.Method == http.MethodGet
		q, ok := positionQuery(r, get)
		if !ok || q.Has("saved") {
			s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile and valid cursor."})
			return
		}
		profile := q.Get("profileId")
		if get {
			page, err := s.store.ResumeEntries(r.Context(), kind, profile, q.Get("after"))
			if err != nil {
				s.storeError(w, r, err)
				return
			}
			s.writeJSON(w, r, http.StatusOK, page)
			return
		}
		var fields resumeFields
		if e := s.decodeJSON(w, r, &fields, 256<<10); e != nil {
			s.writeAPIError(w, r, *e)
			return
		}
		c, ok := fields.command(kind)
		keys := r.Header.Values("Idempotency-Key")
		if !ok || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
			s.writeValidationError(w, r, map[string]string{"action": "Check the entry, order and request key."})
			return
		}
		id, replay, err := s.store.ChangeResumeEntry(r.Context(), domain.ResumeEntryWrite{
			Kind: kind, Token: identityFrom(r).ID, Profile: profile, Key: keys[0], Command: c, Now: s.now().UTC(),
		})
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		if replay {
			w.Header().Set("Idempotency-Replayed", "true")
		}
		if c.Action == "CREATE" {
			s.writeJSON(w, r, http.StatusOK, map[string]string{"id": id})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
