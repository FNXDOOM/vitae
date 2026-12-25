package api

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func referenceCommand(fields resumeFields) (domain.ReferenceCommand, bool) {
	var c domain.ReferenceCommand
	if json.Unmarshal(fields["action"], &c.Action) != nil {
		return c, false
	}
	switch c.Action {
	case "CREATE":
		return c, fields.exact("action")
	case "SAVE", "REMOVE", "RESTORE":
		var row resumeFields
		if !fields.exact("action", "entry") || json.Unmarshal(fields["entry"], &row) != nil ||
			!row.exact("id", "revision", "name", "relation", "company", "email", "phone") {
			return c, false
		}
		var entry domain.Reference
		if json.Unmarshal(fields["entry"], &entry) != nil || !validID(entry.ID) ||
			strings.ContainsRune(entry.ID, 0) || entry.Revision.IsZero() {
			return c, false
		}
		entry.Revision = entry.Revision.UTC()
		c.Entry = &entry
		return c, true
	default:
		return c, false
	}
}

func (s *Server) references(w http.ResponseWriter, r *http.Request) {
	get := r.Method == http.MethodGet
	q, ok := positionQuery(r, get)
	profile, after := q.Get("profileId"), q.Get("after")
	if !ok || q.Has("saved") || strings.ContainsRune(profile, 0) || strings.ContainsRune(after, 0) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile and valid cursor."})
		return
	}
	if get {
		page, err := s.store.ProfileReferences(r.Context(), profile, after)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, page)
		return
	}
	var fields resumeFields
	if e := s.decodeJSON(w, r, &fields, 16<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	c, ok := referenceCommand(fields)
	if !ok || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"action": "Check the reference and request key."})
		return
	}
	id, replay, err := s.store.ChangeReference(r.Context(), domain.ReferenceWrite{
		Profile: profile, Token: identityFrom(r).ID, Key: keys[0], Command: c, Now: s.now().UTC(),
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
