package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

type entrySpec struct {
	key, prefix, name, text string
	fields                  []string
}

var draftSpecs = []entrySpec{
	{"experience", "experience", "Experience", "bullets", []string{"role", "company", "descriptor"}},
	{"volunteering", "experience", "Volunteering", "bullets", []string{"role", "company", "descriptor"}},
	{"projects", "project", "Projects", "bullets", []string{"name", "link"}},
	{"education", "education", "Education", "notes", []string{"degree", "school"}},
	{"certifications", "certification", "Certifications", "name", []string{"issuer", "credentialId", "link"}},
	{"publications", "publication", "Publications", "citation", []string{"link"}},
}

func entrySpecFor(key string) entrySpec {
	for _, spec := range draftSpecs {
		if spec.key == key {
			return spec
		}
	}
	return entrySpec{}
}

func validEntryRequest(e *domain.DraftSectionAddition, op domain.SectionOperation) bool {
	if op == domain.SyncProfile {
		return validSelection(e.Selection, 2000)
	}
	if op == domain.EntrySkills {
		return validSelection(e.Selection, 200) && e.UnitID != "" && validBasicText(e.UnitID, 200)
	}
	if op == domain.EditEntry {
		return validEntryDetails(e.UnitID, e.Entry) && (e.SkillsRevision == "" && e.Selection == nil || e.SkillsRevision != "" && validSelection(e.Selection, 200))
	}
	if op != domain.AddEntry {
		return e.Share == (op == domain.PushEntry) && e.Section == "" && e.Entry == nil && e.UnitID != "" && validBasicText(e.UnitID, 200)
	}
	spec := entrySpecFor(e.Section)
	if spec.key == "" || e.Share || e.UnitID != "" {
		return false
	}
	fields := e.Entry
	values := map[string]string{}
	for _, key := range append(slices.Clone(spec.fields), spec.text) {
		var v string
		limit := 200
		switch key {
		case spec.text:
			limit = 10000
		case "descriptor":
			limit = 300
		case "link":
			limit = 500
		}
		if string(fields[key]) == "null" || json.Unmarshal(fields[key], &v) != nil || !validBasicText(v, limit) {
			return false
		}
		values[key] = documentTrim(v)
	}
	switch spec.prefix {
	case "experience":
		if values["role"] == "" && values["company"] == "" {
			return false
		}
	case "education":
		if values["degree"] == "" && values["school"] == "" {
			return false
		}
	case "project", "certification":
		if values["name"] == "" {
			return false
		}
	case "publication":
		return values["citation"] != "" && len(fields) == 2
	}
	return validEntryDates(fields, spec.prefix, len(values))
}

func validEntryDates(fields domain.JSONObject, kind string, textCount int) bool {
	dates := []string{"startYear", "startMonth", "endYear", "endMonth"}
	count := textCount + 4
	if kind == "certification" {
		dates = []string{"year", "month", "expiryYear", "expiryMonth"}
	} else {
		count++
		if v := string(fields["current"]); v != "true" && v != "false" {
			return false
		}
	}
	for _, key := range dates {
		var n *int
		if json.Unmarshal(fields[key], &n) != nil {
			return false
		}
		if n == nil {
			continue
		}
		if strings.HasSuffix(strings.ToLower(key), "year") {
			if *n < 1900 || *n > 2100 {
				return false
			}
		} else if *n < 1 || *n > 12 {
			return false
		}
	}
	return len(fields) == count
}

// Only these five record types may move between the live and application profiles.
type builtInEntry struct {
	spec  entrySpec
	id    string
	value any
}

func builtInIndex(p snapshotProfile) (map[string]builtInEntry, error) {
	m := map[string]builtInEntry{}
	duplicate := false
	add := func(section, id string, value any) {
		spec := entrySpecFor(section)
		key := spec.prefix + ":" + id
		if _, ok := m[key]; ok || id == "" {
			duplicate = true
		}
		m[key] = builtInEntry{spec, id, value}
	}
	for _, e := range p.Experience {
		k := "experience"
		if e.Volunteering {
			k = "volunteering"
		}
		add(k, e.ID, e)
	}
	for _, e := range p.Projects {
		add("projects", e.ID, e)
	}
	for _, e := range p.Education {
		add("education", e.ID, e)
	}
	for _, e := range p.Certifications {
		add("certifications", e.ID, e)
	}
	for _, e := range p.Publications {
		add("publications", e.ID, e)
	}
	if duplicate {
		return nil, ErrConflict
	}
	return m, nil
}

func replaceBuiltIn[T any](rows []T, value T, id func(T) string) []T {
	rows = slices.Clone(rows)
	for i, v := range rows {
		if id(v) == id(value) {
			rows[i] = value
			return rows
		}
	}
	return append(rows, value)
}

func (e builtInEntry) put(p *snapshotProfile) {
	switch v := e.value.(type) {
	case snapshotExperience:
		p.Experience = replaceBuiltIn(p.Experience, v, func(x snapshotExperience) string { return x.ID })
	case snapshotProject:
		p.Projects = replaceBuiltIn(p.Projects, v, func(x snapshotProject) string { return x.ID })
	case snapshotEducation:
		p.Education = replaceBuiltIn(p.Education, v, func(x snapshotEducation) string { return x.ID })
	case snapshotCertification:
		p.Certifications = replaceBuiltIn(p.Certifications, v, func(x snapshotCertification) string { return x.ID })
	case snapshotPublication:
		p.Publications = replaceBuiltIn(p.Publications, v, func(x snapshotPublication) string { return x.ID })
	}
}

func newBuiltIn(edit *domain.DraftSectionAddition) (builtInEntry, error) {
	id, err := randomid.New("entry_")
	if err != nil {
		return builtInEntry{}, err
	}
	e := builtInEntry{spec: entrySpecFor(edit.Section), id: id}
	raw, err := json.Marshal(edit.Entry)
	if err != nil {
		return e, err
	}
	switch e.spec.prefix {
	case "experience":
		v := snapshotExperience{ID: id, Volunteering: edit.Section == "volunteering", SkillIDs: []string{}}
		err = json.Unmarshal(raw, &v)
		e.value = v
	case "project":
		v := snapshotProject{ID: id, SkillIDs: []string{}}
		err = json.Unmarshal(raw, &v)
		e.value = v
	case "education":
		v := snapshotEducation{ID: id}
		err = json.Unmarshal(raw, &v)
		e.value = v
	case "certification":
		var v snapshotCertification
		err = json.Unmarshal(raw, &v)
		v.ID, v.OnResumes = id, true
		v.Name = documentTrim(v.Name)
		e.value = v
	case "publication":
		var v snapshotPublication
		err = json.Unmarshal(raw, &v)
		v.ID, v.OnResumes = id, true
		v.Citation = documentTrim(v.Citation)
		e.value = v
	default:
		return e, ErrValidation
	}
	return e, err
}

func (e builtInEntry) skills() []string {
	switch v := e.value.(type) {
	case snapshotExperience:
		return v.SkillIDs
	case snapshotProject:
		return v.SkillIDs
	}
	return nil
}

func (e builtInEntry) preview(text string) string {
	return entryPreview(e.value, text)
}

func entryPreview(value any, text string) string {
	var parts []string
	var dates *snapshotDateSpan
	date := func(year, month *float64) string {
		if year == nil {
			if month != nil {
				return fmt.Sprintf("Month %02.0f", *month)
			}
			return ""
		}
		if month == nil {
			return fmt.Sprintf("%.0f", *year)
		}
		return fmt.Sprintf("%.0f-%02.0f", *year, *month)
	}
	switch v := value.(type) {
	case snapshotCustomItem:
		parts = []string{v.Title, v.Subtitle, v.Link}
		dates = &v.snapshotDateSpan
	case snapshotExperience:
		parts = []string{v.Role, v.Company, v.Descriptor, v.Location}
		dates = &v.snapshotDateSpan
	case snapshotProject:
		parts = []string{v.Name, v.Link}
		dates = &v.snapshotDateSpan
	case snapshotEducation:
		parts = []string{v.Degree, v.School}
		dates = &v.snapshotDateSpan
	case snapshotCertification:
		parts = []string{v.Issuer, v.CredentialID, v.Link, date(v.Year, v.Month), date(v.ExpiryYear, v.ExpiryMonth)}
	case snapshotPublication:
		parts = []string{v.Link}
	}
	if dates != nil {
		end := date(dates.EndYear, dates.EndMonth)
		if dates.Current {
			end = strings.TrimSpace("Current " + end)
		}
		parts = append(parts, date(dates.StartYear, dates.StartMonth), end)
	}
	parts = append(parts, text)
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), "\n")
}

// Sort ranks are live database metadata, not part of a saved profile.
func sameBuiltIn(a, b builtInEntry) bool {
	left, err := json.Marshal(a.value)
	right, other := json.Marshal(b.value)
	return err == nil && other == nil && string(left) == string(right)
}

func validRoleDates(v domain.Experience) bool {
	for _, year := range []*int{v.StartYear, v.EndYear} {
		if year != nil && (*year < 1900 || *year > 2100) {
			return false
		}
	}
	for _, month := range []*int{v.StartMonth, v.EndMonth} {
		if month != nil && (*month < 1 || *month > 12) {
			return false
		}
	}
	return true
}

// Export the displayed wording, never an old snapshot's bullets or notes.
// Reuse profile insertion constraints and reject collisions instead of upserting.
func (w *documentWrite) exportEntry(e builtInEntry, text string, save bool) error {
	if len(e.skills()) != 0 || !validBasicText(text, 10000) {
		return ErrConflict
	}
	raw, err := json.Marshal(e.value)
	if err != nil {
		return err
	}
	kind := domain.EntryKind(e.spec.key)
	profile := w.request.ProfileID
	switch e.spec.prefix {
	case "experience":
		var v domain.Experience
		if json.Unmarshal(raw, &v) != nil || !validBasicText(v.Role, 200) || !validBasicText(v.Company, 200) || !validBasicText(v.Descriptor, 300) || !validBasicText(v.Location, 200) ||
			!validRoleDates(v) {
			return ErrConflict
		}
		v.Bullets, v.Revision = text, w.docRevision.Time
		if save {
			return w.s.insertExperience(w.ctx, w.tx, profile, v, w.now)
		}
	case "project", "education":
		var v domain.ProfileEntry
		if json.Unmarshal(raw, &v) != nil {
			return ErrConflict
		}
		v.Revision = w.docRevision.Time
		if kind == domain.Projects {
			v.Bullets = text
		} else {
			v.Notes = text
		}
		if !validProfileEntry(kind, &v) {
			return ErrConflict
		}
		section, err := sectionFor(kind)
		if err != nil {
			return err
		}
		if save {
			return w.s.insertProfileEntry(w.ctx, w.tx, section, profile, v, w.now)
		}
	case "certification", "publication":
		var v domain.ResumeEntry
		if json.Unmarshal(raw, &v) != nil || documentTrim(text) == "" {
			return ErrConflict
		}
		v.Revision = w.docRevision.Time
		if kind == domain.Certifications {
			v.Name = text
		} else {
			v.Citation = text
		}
		list, err := resumeListFor(kind)
		if err != nil || !list.valid(&v) {
			return ErrConflict
		}
		if save {
			return w.s.insertResumeEntry(w.ctx, w.tx, list, domain.ResumeEntryWrite{Profile: profile, Now: w.now, Command: domain.ResumeEntryCommand{Action: "RESTORE"}}, v)
		}
	default:
		return ErrConflict
	}
	return nil
}

func (w *documentWrite) draftEntry(state sectionState, revision string, head sql.NullString, format ProfileUnitFormatter, op domain.SectionOperation, edit *domain.DraftSectionAddition, out *domain.DraftSectionChoices) error {
	doc := state.draft
	profile := doc.Profile
	before := currentCopy(w.frozen)
	live := profile
	if before.Own && (op == domain.PushEntry || op == domain.PullEntry || op == domain.SyncProfile) {
		settings, h, s, err := w.s.loadSnapshotProfileSettingsTx(w.ctx, w.tx, w.request.ProfileID)
		if err != nil {
			return err
		}
		live, err = w.s.loadSnapshotProfileTx(w.ctx, w.tx, w.request.ProfileID, h, s, settings)
		if err != nil {
			return err
		}
	}
	raw, err := json.Marshal(live)
	if err != nil || len(raw) > 16<<20 {
		return ErrConflict
	}
	revisionFor := func(operation domain.SectionOperation) (string, error) {
		scope := revision
		if operation == domain.EntrySkills && state.skillsScope != "" {
			scope = state.skillsScope
		}
		binding, err := json.Marshal([]any{operation, scope, doc.Language, raw, head, w.rawUnits.Raw, w.rawTrimmed.Raw, w.generator, w.frozen.Raw, w.docRevision.Time, w.appRevision.Time})
		return auth.HashToken(string(binding)), err
	}
	out.Revision, err = revisionFor(op)
	if err != nil {
		return err
	}
	if edit != nil && edit.Revision != out.Revision {
		return ErrConflict
	}
	if op == domain.EditEntry && edit != nil && edit.SkillsRevision != "" {
		skillsRevision, err := revisionFor(domain.EntrySkills)
		if err != nil || skillsRevision != edit.SkillsRevision {
			return ErrConflict
		}
		return w.entrySkills(state, edit, out, format)
	}
	if op == domain.EntrySkills {
		return w.entrySkills(state, edit, out, format)
	}
	if op == domain.SyncProfile {
		return w.syncProfile(doc, live, format, edit, out)
	}
	if op == domain.EditEntry {
		return w.editEntryDetails(doc, format, edit, out)
	}
	held, err := builtInIndex(profile)
	if err != nil {
		return err
	}
	source, err := builtInIndex(live)
	if err != nil {
		return err
	}
	units := map[string]domain.DocumentUnit{}
	for _, u := range doc.Units {
		units[u.ID] = u
	}
	incoming := map[string]domain.DocumentUnit{}
	custom := map[string]customTransfer{}
	ownCustom, err := indexCustom(profile)
	if err != nil {
		return err
	}
	liveCustom, err := indexCustom(live)
	if err != nil {
		return err
	}
	added := map[string]bool{}
	for _, id := range before.Added {
		added[id] = true
	}
	switch op {
	case domain.AddEntry:
		for _, spec := range draftSpecs {
			out.Choices = append(out.Choices, domain.DraftSectionChoice{Key: spec.key, Name: spec.name})
		}
	case domain.PushEntry:
		for _, u := range doc.Units {
			if strings.HasPrefix(u.ID, "custom-") && validBasicText(u.ID, 200) && (u.Unverified == nil || len(*u.Unverified) == 0) {
				if t, detail, ok := customPush(u, ownCustom, liveCustom, added); ok {
					custom[u.ID] = t
					name := t.export.Title + ": " + u.Label
					if t.section.Format == "INLINE" {
						name = t.export.Title + " (all lines)"
					}
					if t.create {
						name += " · new section"
					}
					out.Choices = append(out.Choices, domain.DraftSectionChoice{Key: u.ID, Name: name, Format: "SHARE", Detail: detail})
				}
				continue
			}
			e, ok := held[u.ID]
			if !ok || !added[u.ID] || source[u.ID].id != "" || u.Unverified != nil && len(*u.Unverified) > 0 || !validBasicText(u.ID, 200) || w.exportEntry(e, u.Text, false) != nil || e.preview(u.Text) == "" {
				continue
			}
			out.Choices = append(out.Choices, domain.DraftSectionChoice{Key: u.ID, Name: e.spec.name + ": " + u.Label, Format: "SHARE", Detail: e.preview(u.Text)})
		}
	case domain.PullEntry:
		fresh, err := format(raw, doc.Language)
		if err != nil {
			return err
		}
		labels := map[string]string{}
		if len(before.Edited) > 0 {
			copyJSON, err := json.Marshal(profile)
			if err != nil {
				return err
			}
			own, err := format(copyJSON, doc.Language)
			if err != nil {
				return err
			}
			for _, u := range own {
				labels[u.ID] = u.Label
			}
		}
		for _, u := range fresh {
			if strings.HasPrefix(u.ID, "custom-") && units[u.ID].ID == "" && validBasicText(u.ID, 200) {
				if t, unit, ok := customPull(u, ownCustom, liveCustom, before, added); ok {
					custom[u.ID], incoming[u.ID] = t, unit
					detail := unit.Text
					if t.section.Format == "ENTRIES" {
						detail = entryPreview(t.item, unit.Text)
					}
					out.Choices = append(out.Choices, domain.DraftSectionChoice{Key: u.ID, Name: t.section.Title + ": " + unit.Label, Format: "ADD", Detail: detail})
				}
				continue
			}
			e, ok := source[u.ID]
			if !ok || added[u.ID] || !validBasicText(u.ID, 200) {
				continue
			}
			mode := "ADD"
			text := u.Text
			if old, present := units[u.ID]; present {
				if !before.Own || sameBuiltIn(e, held[u.ID]) && !slices.Contains(before.Edited, u.ID) {
					continue
				}
				mode = "UPDATE"
				text = old.Text
			}
			detail := e.preview(text)
			if mode == "ADD" && slices.Contains(before.Edited, u.ID) {
				// Reinstating omitted wording must not overwrite a manual title.
				own, exists := held[u.ID]
				if !exists {
					continue
				}
				detail = own.preview(text)
				e = own
				if label, ok := labels[u.ID]; ok {
					u.Label = label
				}
			}
			incoming[u.ID] = u
			out.Choices = append(out.Choices, domain.DraftSectionChoice{Key: u.ID, Name: e.spec.name + ": " + u.Label, Format: mode, Detail: detail})
		}
	}
	if edit == nil {
		return nil
	}
	if err := w.checkRevision(); err != nil {
		return err
	}
	if err := w.beginOwnedEdit(profile, before); err != nil {
		return err
	}
	after := before
	after.Edited = slices.Clone(before.Edited)
	after.Added = slices.Clone(before.Added)
	id := edit.UnitID
	detail := "Added a draft entry"
	key := edit.Section
	trimChanged := false
	if op == domain.AddEntry {
		e, err := newBuiltIn(edit)
		if err != nil {
			return err
		}
		e.put(&profile)
		id = e.spec.prefix + ":" + e.id
		after.Added = append(after.Added, id)
		after.Own = true
		raw, err := json.Marshal(profile)
		if err != nil {
			return err
		}
		all, err := format(raw, doc.Language)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(all, func(u domain.DocumentUnit) bool { return u.ID == id })
		if i < 0 {
			return ErrConflict
		}
		unit := all[i]
		unit.Text = cleanUnitText(id, unit.Text)
		if err := w.insertSectionUnit(profile, key, unit); err != nil {
			return err
		}
		detail = "Added " + unit.Label
	} else {
		i := slices.IndexFunc(out.Choices, func(c domain.DraftSectionChoice) bool { return c.Key == id })
		if i < 0 {
			return ErrConflict
		}
		choice := out.Choices[i]
		if op == domain.PushEntry {
			if t, ok := custom[id]; ok {
				if err := w.shareCustom(t, &after); err != nil {
					return err
				}
			} else if err := w.exportEntry(held[id], units[id].Text, true); err != nil {
				return err
			}
			after.Added = slices.DeleteFunc(after.Added, func(k string) bool { return k == id })
			detail = "Copied to shared profile: " + choice.Name
		} else {
			e := source[id]
			if t, ok := custom[id]; ok {
				key = "custom:" + t.section.ID
				if before.Own {
					t.put(&profile)
				}
			} else if choice.Format == "ADD" && slices.Contains(before.Edited, id) {
				e = held[id]
			} else if before.Own {
				e.put(&profile)
				after.Edited = slices.DeleteFunc(after.Edited, func(k string) bool { return k == id })
				for _, skill := range live.Skills {
					if slices.Contains(e.skills(), skill.ID) && !slices.ContainsFunc(profile.Skills, func(s snapshotSkill) bool { return s.ID == skill.ID }) {
						profile.Skills = append(profile.Skills, skill)
					}
				}
			}
			if choice.Format == "ADD" {
				if key == "" {
					key = e.spec.key
				}
				if err := w.insertSectionUnit(profile, key, incoming[id]); err != nil {
					return err
				}
				n := len(w.trimmed)
				w.trimmed = slices.DeleteFunc(w.trimmed, func(c domain.TrimmedEntry) bool {
					return c.Unit != nil && c.Unit.ID == id || c.UnitID != nil && *c.UnitID == id
				})
				trimChanged = n != len(w.trimmed)
				detail = "Added from profile: " + choice.Name
			} else {
				for j := range w.units {
					if w.units[j].ID == id {
						w.units[j].Label = incoming[id].Label
					}
				}
				detail = "Updated details from profile: " + choice.Name
			}
		}
	}
	if after.Own {
		after.Profile = &profile
	}
	if err := w.finishOwnedEdit(before, after, detail, trimChanged); err != nil {
		return err
	}
	// A sent copy keeps the delivery layout, even for an omitted section.
	if key != "" && !w.sentCopy {
		return w.showSection(state, key)
	}
	return nil
}
