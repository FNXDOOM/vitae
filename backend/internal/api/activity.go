package api

import (
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func validOffer(terms *domain.OfferTerms) bool {
	if terms == nil {
		return false
	}
	for _, field := range []struct {
		value *string
		limit int
	}{{terms.Salary, 200}, {terms.Holidays, 200}, {terms.Office, 300}} {
		if field.value == nil {
			return false
		}
		*field.value = strings.TrimSpace(*field.value)
		if strings.ContainsRune(*field.value, 0) || len(utf16.Encode([]rune(*field.value))) > field.limit {
			return false
		}
	}
	for _, value := range []*string{terms.StartDate, terms.DecideBy} {
		if value == nil {
			return false
		}
		if *value != "" {
			date, err := time.Parse("2006-01-02", *value)
			if err != nil || date.Year() < 1 {
				return false
			}
		}
	}
	return true
}

func (s *Server) handleActivity(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	app, profile := r.PathValue("id"), q.Get("profileId")
	if !s.config.Activity {
		w.WriteHeader(404)
		return
	}
	after := q.Get("roleAfter")
	history := q.Get("historyAfter")
	older := len(q) == 2 && r.Method == http.MethodGet && len(q["historyAfter"]) == 1 && history != "" && len(history) <= 80
	page := len(q) == 2 && r.Method == http.MethodGet && s.config.MatchSkills && !identityFrom(r).ReadOnly && len(q["roleAfter"]) == 1 && draftRevision.MatchString(after)
	if err != nil || (len(q) != 1 && !page && !older) || len(q["profileId"]) != 1 || !validID(app) || !validID(profile) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose an application and profile."})
		return
	}
	if r.Method == http.MethodGet {
		data, err := s.store.Activity(r.Context(), app, profile, s.now().UTC(), s.config.InterviewPrep, history)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		if identityFrom(r).ReadOnly || !s.requirementsAllowed(http.MethodPost) || !s.documentClientAllowed(identityFrom(r)) {
			data.RequirementsCheck = ""
		}
		if !s.config.MatchSkills || identityFrom(r).ReadOnly {
			for i := range data.Match {
				data.Match[i].Addable = ""
			}
		} else {
			for _, item := range data.Match {
				if item.Addable != "" && item.KnownGapID == "" {
					data.SkillRoles, err = s.store.SkillRoles(r.Context(), profile, after)
					if err != nil {
						s.storeError(w, r, err)
						return
					}
					break
				}
			}
		}
		s.writeJSON(w, r, 200, data)
		return
	}
	var body struct {
		domain.ActivityChange
		Text *string `json:"text"`
	}
	if e := s.decodeJSON(w, r, &body, 64<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	key := r.Header.Get("Idempotency-Key")
	change := body.ActivityChange
	noteUndo := change.Kind == "DELETE_NOTE" || change.Kind == "RESTORE_NOTE"
	tick := change.Kind == "TICK_PREP"
	if (noteUndo && !s.config.NoteUndo) || (tick && !s.config.InterviewPrep) {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if (!noteUndo && change.Created != nil) || (!tick && (change.Index != nil || change.Done != nil)) {
		s.writeValidationError(w, r, map[string]string{"kind": "Unexpected activity fields."})
		return
	}
	if change.Kind == "ADD_SKILL" && !s.config.MatchSkills {
		w.WriteHeader(404)
		return
	}
	if change.Kind != "ADD_SKILL" && change.Skill != nil {
		s.writeValidationError(w, r, map[string]string{"skill": "Unexpected skill."})
		return
	}
	if tick {
		if body.Text != nil || change.Offer != nil || change.Index == nil || *change.Index < 0 || *change.Index >= domain.MaxPrepItems || change.Done == nil {
			s.writeValidationError(w, r, map[string]string{"index": "Choose a checklist item and its completion state."})
			return
		}
	} else if change.Kind == "OFFER" {
		if body.Text != nil || change.Details != nil || !validOffer(change.Offer) {
			s.writeValidationError(w, r, map[string]string{"offer": "Supply all offer terms with valid calendar dates."})
			return
		}
	} else if body.Text == nil || change.Offer != nil {
		s.writeValidationError(w, r, map[string]string{"text": "Include only the requested activity fields."})
		return
	} else if noteUndo {
		change.Text = *body.Text
	} else {
		change.Text = strings.TrimSpace(*body.Text)
	}
	limit := 5000
	interview := change.Kind == "ROUND" || change.Kind == "NEXT_ROUND"
	if interview {
		limit = 10000
	}
	if d := change.Details; d != nil {
		if !interview || d.Place == nil || d.People == nil || d.Minutes == nil || *d.Minutes < 0 || *d.Minutes > 1440 ||
			strings.ContainsRune(*d.Place+*d.People, 0) || len(utf16.Encode([]rune(*d.Place))) > 300 || len(utf16.Encode([]rune(*d.People))) > 2000 {
			s.writeValidationError(w, r, map[string]string{"details": "Check the place, people and duration."})
			return
		}
		*d.Place = strings.TrimSpace(*d.Place)
		*d.People = strings.TrimSpace(*d.People)
	}
	create := change.ID == "" && change.ItemRevision == nil
	edit := validID(change.ID) && change.ItemRevision != nil && !change.ItemRevision.IsZero()
	validTarget := false
	switch change.Kind {
	case "DELETE_NOTE", "RESTORE_NOTE":
		validTarget = edit && change.Created != nil && !change.Created.IsZero() && strings.TrimSpace(change.Text) != ""
	case "TICK_PREP":
		validTarget = edit
	case "ADD_SKILL":
		limit = 2000
		d := change.Skill
		validTarget = create && change.Text == *body.Text && d != nil && d.Index != nil && *d.Index >= 0 && *d.Index < 100 && d.Name != "" && len(utf16.Encode([]rune(d.Name))) <= 200 && (d.Role == "" && d.Evidence == "" || len(d.Role) == 64) && len(utf16.Encode([]rune(d.Evidence))) <= 500 && !strings.ContainsAny(d.Evidence, "\x00\r\n")
	case "MARK_GAP", "FORGET_GAP":
		limit = 2000
		validTarget = change.Text == *body.Text && ((change.Kind == "MARK_GAP" && create) || (change.Kind == "FORGET_GAP" && validID(change.ID) && change.ItemRevision == nil))
	case "NOTE", "OFFER":
		validTarget = create || edit
	case "ROUND":
		validTarget = edit
	case "NEXT_ROUND":
		validTarget = (create || edit) && change.Details != nil
	}
	if !validTarget || len(r.Header.Values("Idempotency-Key")) != 1 || !validIdempotencyKey(key) || change.Revision.IsZero() ||
		(!tick && change.Text == "" && change.Details == nil && change.Offer == nil) || strings.ContainsRune(change.Text, 0) ||
		len(utf16.Encode([]rune(change.Text))) > limit {
		s.writeValidationError(w, r, map[string]string{"text": "Check the activity fields, revision and request key."})
		return
	}
	replay, err := s.store.ChangeActivity(r.Context(), identityFrom(r).ID, profile, app, key, change, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(204)
}
