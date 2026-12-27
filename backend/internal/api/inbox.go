package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) savedMailReady() bool {
	return s.config.GmailRead && (s.config.Standalone || s.config.NextInternalURL != "")
}

func (s *Server) handleInboxMessages(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	profile := q.Get("profileId")
	read := r.Method == "GET"
	valid := err == nil && mobileResourceID.MatchString(profile) && len(q["profileId"]) == 1
	if read {
		valid = valid && len(q["view"]) == 1 && (q.Get("view") == "linked" || q.Get("view") == "unlinked") && (len(q) == 2 || len(q) == 3 && len(q["after"]) == 1 && mobileResourceID.MatchString(q.Get("after")))
	} else {
		valid = valid && len(q) == 1
	}
	if !valid {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile and inbox view."})
		return
	}
	if !s.config.Standalone {
		access, err := s.postMobileInternal(r.Context(), r.Header.Get("Authorization"), auth.MobileReadPath, map[string]string{"operation": "inboxAccess", "profileId": profile})
		if err != nil || access.status != 200 || strings.TrimSpace(string(access.body)) != `{"allowed":true}` {
			s.writeReadError(w, r, err)
			return
		}
	}
	if read {
		items, err := s.store.InboxMessages(r.Context(), identityFrom(r).ID, profile, q.Get("after"), q.Get("view") == "unlinked", s.now().UTC())
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		var next *string
		if len(items) > 20 {
			items = items[:20]
			next = &items[19].ID
		}
		s.writeJSON(w, r, 200, map[string]any{"items": items, "nextCursor": next, "profileId": profile})
		return
	}
	var c domain.MailChange
	var raw json.RawMessage
	if e := s.decodeJSON(w, r, &raw, 2048); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	fields := profileFields(raw)
	if json.Unmarshal(raw, &c) != nil || fields == nil {
		s.writeValidationError(w, r, map[string]string{"action": "Review the message and try again."})
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	target := mobileResourceID.MatchString(c.ApplicationID) && c.ApplicationRevision != nil && !c.ApplicationRevision.IsZero()
	switch c.Action {
	case "MOVE":
		target = target && fields.exact("id", "revision", "action", "applicationId", "applicationRevision", "sourceId", "sourceRevision") &&
			s.config.InboxMove && mobileResourceID.MatchString(c.SourceID) && c.SourceID != c.ApplicationID && c.SourceRevision != nil && !c.SourceRevision.IsZero()
	case "LINK", "UNLINK", "HANDLE", "REOPEN":
		target = target && fields.exact("id", "revision", "action", "applicationId", "applicationRevision")
	case "DISMISS":
		target = fields.exact("id", "revision", "action")
	default:
		target = false
	}
	if !target || len(keys) != 1 || !validIdempotencyKey(keys[0]) || !mobileResourceID.MatchString(c.ID) || len(c.Revision) != 64 {
		s.writeValidationError(w, r, map[string]string{"action": "Review the message and try again."})
		return
	}
	replay, err := s.store.ManageMessage(r.Context(), identityFrom(r).ID, profile, keys[0], c, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(204)
}
