package api

import (
	"encoding/json"
	"net/http"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Server) sectionAdditionsEnabled() bool {
	return s.config.Standalone && s.config.DraftSections && s.config.GoDocumentWrites && s.config.DraftSectionAdditions
}

func (s *Server) draftSectionAdditions(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.ImportSection)
}

func (s *Server) draftCustomEnabled() bool {
	return s.config.Standalone && s.config.DraftSections && s.config.GoDocumentWrites && s.config.DraftCustomSections
}

func (s *Server) draftCustomSections(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.CreateSection)
}

func (s *Server) draftItemsEnabled() bool {
	return s.config.Standalone && s.config.DraftSections && s.config.GoDocumentWrites && s.config.DraftCustomItems
}

func (s *Server) draftCustomItems(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.AddCustomItem)
}

func (s *Server) entryEnabled(flag bool) bool {
	return flag && s.config.Standalone && s.config.DraftSections && s.config.GoDocumentWrites
}
func (s *Server) sentCopyEnabled() bool {
	return s.config.Standalone && s.config.GoDocumentWrites && s.config.SentCopyEdits
}

func (s *Server) sentCustomSections(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.SentCustomSection)
}

func (s *Server) sentEntrySkills(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.SentEntrySkills)
}

func (s *Server) sentCustomItems(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.SentCustomItem)
}

func (s *Server) sentEntries(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.SentAdd)
}

func (s *Server) sentProfileSync(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.SentSync)
}

func (s *Server) sentProfilePull(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.SentPull)
}

func (s *Server) sentProfilePush(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.SentPush)
}

func (s *Server) sentHeader(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.SentHeader)
}

func (s *Server) sentEntryDetails(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.SentEntry)
}

func (s *Server) draftEntryDetails(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.EditEntry)
}

func (s *Server) draftEntrySkills(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.EntrySkills)
}
func (s *Server) draftProfileSync(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.SyncProfile)
}

func (s *Server) draftHeader(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.EditHeader)
}

func (s *Server) draftEntries(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.AddEntry)
}
func (s *Server) draftProfilePull(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.PullEntry)
}
func (s *Server) draftProfilePush(w http.ResponseWriter, r *http.Request) {
	s.addSection(w, r, domain.PushEntry)
}

func decodeSectionEdit(fields domain.JSONObject, op domain.SectionOperation) (*domain.DraftSectionAddition, bool) {
	edit := &domain.DraftSectionAddition{Confirm: true}
	if string(fields["confirm"]) != "true" || json.Unmarshal(fields["revision"], &edit.Revision) != nil || !draftRevision.MatchString(edit.Revision) {
		return nil, false
	}
	switch op {
	case domain.EntrySkills, domain.SentEntrySkills:
		return edit, resumeFields(fields).exact("revision", "confirm", "unitId", "skills") && json.Unmarshal(fields["unitId"], &edit.UnitID) == nil && json.Unmarshal(fields["skills"], &edit.Selection) == nil
	case domain.SyncProfile, domain.SentSync:
		return edit, resumeFields(fields).exact("revision", "confirm", "take") && json.Unmarshal(fields["take"], &edit.Selection) == nil
	case domain.EditEntry, domain.SentEntry:
		if json.Unmarshal(fields["unitId"], &edit.UnitID) != nil || json.Unmarshal(fields["entry"], &edit.Entry) != nil {
			return nil, false
		}
		if resumeFields(fields).exact("revision", "confirm", "unitId", "entry") {
			return edit, true
		}
		return edit, resumeFields(fields).exact("revision", "confirm", "unitId", "entry", "skills", "skillsRevision") &&
			json.Unmarshal(fields["skills"], &edit.Selection) == nil && edit.Selection != nil &&
			json.Unmarshal(fields["skillsRevision"], &edit.SkillsRevision) == nil && draftRevision.MatchString(edit.SkillsRevision)
	case domain.EditHeader, domain.SentHeader:
		if op == domain.EditHeader && string(fields["useProfile"]) == "true" {
			edit.UseProfile = true
			return edit, resumeFields(fields).exact("revision", "confirm", "useProfile")
		}
		var h domain.JSONObject
		var links []domain.JSONObject
		if !resumeFields(fields).exact("revision", "confirm", "header") || json.Unmarshal(fields["header"], &h) != nil || !resumeFields(h).exact("name", "headline", "email", "phone", "city", "country", "links") || json.Unmarshal(h["links"], &links) != nil {
			return nil, false
		}
		for _, link := range links {
			if !resumeFields(link).exact("label", "url") {
				return nil, false
			}
		}
		return edit, json.Unmarshal(fields["header"], &edit.Header) == nil
	case domain.AddEntry, domain.SentAdd:
		return edit, resumeFields(fields).exact("revision", "confirm", "section", "entry") && json.Unmarshal(fields["section"], &edit.Section) == nil && json.Unmarshal(fields["entry"], &edit.Entry) == nil
	case domain.PushEntry, domain.PullEntry, domain.SentPull, domain.SentPush:
		if op == domain.PushEntry || op == domain.SentPush {
			if string(fields["share"]) != "true" {
				return nil, false
			}
			edit.Share = true
			delete(fields, "share")
		}
		return edit, resumeFields(fields).exact("revision", "confirm", "unitId") && json.Unmarshal(fields["unitId"], &edit.UnitID) == nil
	}
	if op == domain.ImportSection {
		return edit, len(fields) == 3 && json.Unmarshal(fields["section"], &edit.Section) == nil && edit.Section != ""
	}
	c := &domain.DraftCustomSection{}
	edit.Custom = c
	var item domain.JSONObject
	field, value := "title", &c.Title
	if op == domain.AddCustomItem || op == domain.SentCustomItem {
		field, value = "section", &edit.Section
	}
	if !resumeFields(fields).exact("revision", "confirm", field, "format", "item") || json.Unmarshal(fields[field], value) != nil || json.Unmarshal(fields["format"], &c.Format) != nil || json.Unmarshal(fields["item"], &item) != nil || json.Unmarshal(fields["item"], &c.Item) != nil {
		return nil, false
	}
	f := resumeFields(item)
	switch c.Format {
	case "INLINE":
		return edit, f.exact("title")
	case "LINES":
		return edit, f.exact("title", "link")
	case "ENTRIES":
		for _, name := range []string{"startYear", "startMonth", "endYear", "endMonth"} {
			if f[name] == nil {
				return nil, false
			}
			delete(f, name)
		}
		return edit, f.exact("title", "subtitle", "details", "link", "current")
	}
	return nil, false
}

func (s *Server) addSection(w http.ResponseWriter, r *http.Request, op domain.SectionOperation) {
	enabled := map[domain.SectionOperation]bool{
		domain.SentHeader:        s.sentCopyEnabled(),
		domain.SentEntry:         s.sentCopyEnabled(),
		domain.SentAdd:           s.sentCopyEnabled() && s.config.SentEntries,
		domain.SentCustomSection: s.sentCopyEnabled() && s.config.SentCustomSections,
		domain.SentCustomItem:    s.sentCopyEnabled() && s.config.SentCustomItems,
		domain.SentEntrySkills:   s.sentCopyEnabled() && s.config.SentEntrySkills,
		domain.SentPull:          s.sentCopyEnabled() && s.config.SentProfilePull,
		domain.SentSync:          s.sentCopyEnabled() && s.config.SentProfileSync,
		domain.SentPush:          s.sentCopyEnabled() && s.config.SentProfilePush,
		domain.EntrySkills:       s.entryEnabled(s.config.DraftEntrySkills),
		domain.SyncProfile:       s.entryEnabled(s.config.DraftProfileSync),
		domain.EditEntry:         s.entryEnabled(s.config.DraftEntryDetails),
		domain.EditHeader:        s.entryEnabled(s.config.DraftHeader),
		domain.CreateSection:     s.draftCustomEnabled(), domain.ImportSection: s.sectionAdditionsEnabled(), domain.AddCustomItem: s.draftItemsEnabled(),
		domain.AddEntry: s.entryEnabled(s.config.DraftEntries), domain.PullEntry: s.entryEnabled(s.config.DraftProfilePull), domain.PushEntry: s.entryEnabled(s.config.DraftProfilePush),
	}
	if !enabled[op] {
		w.WriteHeader(404)
		return
	}
	q, ok := positionQuery(r, false)
	app, profile := r.PathValue("id"), q.Get("profileId")
	if !ok || !mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(profile) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose an application and profile."})
		return
	}
	var edit *domain.DraftSectionAddition
	var key string
	if r.Method == http.MethodPost {
		var fields domain.JSONObject
		limit := int64(2048)
		if op != domain.ImportSection {
			limit = 96 << 10
		}
		if op == domain.SyncProfile || op == domain.SentSync {
			// Up to 2,000 manual override IDs, each up to 200 UTF-16 units.
			limit = 3 << 20
		}
		if e := s.decodeJSON(w, r, &fields, limit); e != nil {
			s.writeAPIError(w, r, *e)
			return
		}
		keys := r.Header.Values("Idempotency-Key")
		edit, ok = decodeSectionEdit(fields, op)
		combined := op == domain.EditEntry && s.entryEnabled(s.config.DraftEntrySkills) ||
			op == domain.SentEntry && s.sentCopyEnabled() && s.config.SentEntrySkills
		if len(keys) != 1 || !validIdempotencyKey(keys[0]) || !ok || edit.SkillsRevision != "" && !combined {
			s.writeValidationError(w, r, map[string]string{"section": "Confirm one section and its revision."})
			return
		}
		key = keys[0]
	}
	result, replay, err := s.store.DraftSectionAdditions(r.Context(), identityFrom(r).ID, profile, app, key, edit, s.now().UTC(), ai.ProfileResumeUnits, op)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if edit == nil {
		s.writeJSON(w, r, 200, result)
		return
	}
	if replay {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(204)
}

func (s *Server) resumeSections(w http.ResponseWriter, r *http.Request) {
	s.sectionLayout(w, r, false)
}

func (s *Server) sentSections(w http.ResponseWriter, r *http.Request) {
	s.sectionLayout(w, r, true)
}

func (s *Server) sectionLayout(w http.ResponseWriter, r *http.Request, sent bool) {
	q, ok := positionQuery(r, false)
	app := r.PathValue("id")
	if !ok || app != "" && (!mobileResourceID.MatchString(app) || !mobileResourceID.MatchString(q.Get("profileId"))) {
		s.writeValidationError(w, r, map[string]string{"profileId": "Choose one profile."})
		return
	}
	token, profile, now := identityFrom(r).ID, q.Get("profileId"), s.now().UTC()
	if r.Method == http.MethodGet {
		var result any
		var err error
		if sent {
			result, _, err = s.store.SentSections(r.Context(), token, profile, app, "", nil, now)
		} else if app == "" {
			result, err = s.store.ResumeSections(r.Context(), token, profile, now)
		} else {
			result, err = s.store.DraftSections(r.Context(), token, profile, app, now)
		}
		if err != nil {
			s.storeError(w, r, err)
			return
		}
		s.writeJSON(w, r, 200, result)
		return
	}
	var fields domain.JSONObject
	if e := s.decodeJSON(w, r, &fields, 2048); e != nil {
		s.writeAPIError(w, r, *e)
		return
	}
	keys := r.Header.Values("Idempotency-Key")
	invalid := func() {
		s.writeValidationError(w, r, map[string]string{"action": "Choose a section change and send its revision and request key."})
	}
	var edit domain.ResumeSectionEdit
	if sent {
		if string(fields["confirm"]) != "true" {
			invalid()
			return
		}
		delete(fields, "confirm")
	}
	if len(keys) != 1 || !validIdempotencyKey(keys[0]) ||
		json.Unmarshal(fields["revision"], &edit.Revision) != nil || !draftRevision.MatchString(edit.Revision) ||
		json.Unmarshal(fields["action"], &edit.Action) != nil {
		invalid()
		return
	}
	switch edit.Action {
	case "TITLE":
		if string(fields["title"]) == "null" || json.Unmarshal(fields["title"], &edit.Title) != nil {
			invalid()
			return
		}
		delete(fields, "title")
		fallthrough
	case "UP", "DOWN", "HIDE", "SHOW":
		if json.Unmarshal(fields["section"], &edit.Section) != nil || edit.Section == "" {
			invalid()
			return
		}
		delete(fields, "section")
	case "ADDRESS", "LABEL", "SHOW_SKILLS", "HIDE_SKILLS":
	case "FOLLOW":
		if app == "" || sent {
			invalid()
			return
		}
	default:
		invalid()
		return
	}
	if len(fields) != 2 {
		invalid()
		return
	}
	var replayed bool
	var err error
	if sent {
		_, replayed, err = s.store.SentSections(r.Context(), token, profile, app, keys[0], &edit, now)
	} else if app == "" {
		replayed, err = s.store.ChangeResumeSections(r.Context(), token, profile, keys[0], edit, now)
	} else {
		replayed, err = s.store.ChangeDraftSections(r.Context(), token, profile, app, keys[0], edit, now)
	}
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if replayed {
		w.Header().Set("Idempotency-Replayed", "true")
	}
	w.WriteHeader(http.StatusNoContent)
}
