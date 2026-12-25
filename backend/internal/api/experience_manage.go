package api

import (
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type experienceCommandInput struct {
	Action       string     `json:"action"`
	ID           *string    `json:"id"`
	Revision     *time.Time `json:"revision"`
	Volunteering *bool      `json:"volunteering"`
	Entry        *struct {
		experienceInput
		Volunteering *bool `json:"volunteering"`
	} `json:"entry"`
	SkillIDs []string `json:"skillIds"`
	SkillID  *string  `json:"skillId"`
	Attached *bool    `json:"attached"`
	Name     *string  `json:"name"`
}

func (in experienceCommandInput) command() (domain.ExperienceCommand, bool) {
	c := domain.ExperienceCommand{Action: in.Action}
	move := in.Action == "VOLUNTEER"
	snapshot := in.Action == "REMOVE" || in.Action == "RESTORE"
	link, attach := in.Action == "LINK", in.Action == "ATTACH"
	target := move || link || attach
	if (!target && !snapshot && in.Action != "CREATE") ||
		(in.ID != nil) != target || (in.Revision != nil) != target ||
		(in.Volunteering != nil) != (move || in.Action == "CREATE") ||
		(in.Entry != nil) != snapshot || (in.SkillIDs != nil) != (snapshot || link || attach) ||
		(in.Attached != nil) != link || (in.SkillID != nil) != link || (in.Name != nil) != attach {
		return c, false
	}
	if target {
		c.ID, c.Revision = *in.ID, *in.Revision
		if !validID(c.ID) || c.Revision.IsZero() {
			return c, false
		}
	}
	if in.Volunteering != nil {
		c.Volunteering = *in.Volunteering
	}
	if snapshot {
		edit, ok := in.Entry.edit()
		if !ok || in.Entry.Volunteering == nil {
			return c, false
		}
		c.Entry = &domain.Experience{ExperienceEdit: edit, Volunteering: *in.Entry.Volunteering}
		c.ID, c.Revision = edit.ID, edit.Revision
	}
	if !validSkillIDs(in.SkillIDs) {
		return c, false
	}
	c.SkillIDs = in.SkillIDs
	if link {
		c.SkillID, c.Attached = *in.SkillID, *in.Attached
		if !validID(c.SkillID) {
			return c, false
		}
	}
	if attach {
		c.Name = strings.TrimSpace(*in.Name)
		if !validAttachedSkillName(c.Name) {
			return c, false
		}
	}
	return c, true
}

func validAttachedSkillName(name string) bool {
	return name != "" && !strings.ContainsAny(name, "\x00\r\n") && len(utf16.Encode([]rune(name))) <= 100
}

func validSkillIDs(ids []string) bool {
	if len(ids) > 1000 {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !validID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (s *Server) manageExperience(w http.ResponseWriter, r *http.Request) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	profile, id := q.Get("profileId"), q.Get("id")
	get := r.Method == http.MethodGet
	if err != nil || len(q["profileId"]) != 1 || !validID(profile) ||
		(get && (len(q) != 2 || len(q["id"]) != 1 || !validID(id))) || (!get && len(q) != 1) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose a profile and role."})
		return
	}
	if get {
		details, err := s.store.ExperienceDetails(r.Context(), profile, id, s.config.ProfileSkills)
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, http.StatusOK, details)
		return
	}
	var input experienceCommandInput
	if e := s.decodeJSON(w, r, &input, 192<<10); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	if !s.config.ProfileSkills && (input.Action == "LINK" || input.Action == "ATTACH") {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	cmd, ok := input.command()
	if !ok || len(keys) != 1 || !validIdempotencyKey(keys[0]) {
		s.writeValidationError(w, r, map[string]string{"action": "Check the role, skill and request key."})
		return
	}
	created, replay, err := s.store.ManageExperience(r.Context(), identityFrom(r).ID, profile, keys[0], cmd, s.now().UTC())
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	if cmd.Action == "CREATE" {
		s.writeJSON(w, r, http.StatusOK, map[string]string{"id": created})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
