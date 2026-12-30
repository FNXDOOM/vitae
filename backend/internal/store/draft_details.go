package store

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// The same field lists govern the preview and the replacement. The unit's text,
// skill links, identity and eligibility never come from the client.
func detailTextFields(kind string) []string {
	switch kind {
	case "custom-entry":
		return []string{"title", "subtitle", "link"}
	case "custom-line":
		return []string{"link"}
	}
	for _, s := range draftSpecs {
		if s.prefix == kind {
			return s.fields
		}
	}
	return nil
}

func validEntryDetails(id string, fields domain.JSONObject) bool {
	kind, key, ok := strings.Cut(id, ":")
	names := detailTextFields(kind)
	if !ok || key == "" || !validBasicText(id, 200) || names == nil {
		return false
	}
	for _, name := range names {
		limit := 200
		switch name {
		case "title":
			limit = 3000
		case "descriptor", "subtitle":
			limit = 300
		case "link":
			limit = 500
		}
		var text string
		if snapshotRawNull(fields[name]) || json.Unmarshal(fields[name], &text) != nil || !validBasicText(text, limit) {
			return false
		}
	}
	if kind == "publication" || kind == "custom-line" {
		return len(fields) == len(names)
	}
	return validEntryDates(fields, kind, len(names))
}

type detailTarget struct {
	section, name, mark string
	row                 any
}

func detailTargets(p *snapshotProfile) (map[string]detailTarget, error) {
	m := map[string]detailTarget{}
	duplicate := false
	add := func(section, id string, row any) {
		spec := entrySpecFor(section)
		key := spec.prefix + ":" + id
		if _, ok := m[key]; ok || id == "" {
			duplicate = true
		}
		m[key] = detailTarget{section, spec.name, key, row}
	}
	for i, v := range p.Experience {
		section := "experience"
		if v.Volunteering {
			section = "volunteering"
		}
		add(section, v.ID, &p.Experience[i])
	}
	for i, v := range p.Projects {
		add("projects", v.ID, &p.Projects[i])
	}
	for i, v := range p.Education {
		add("education", v.ID, &p.Education[i])
	}
	for i, v := range p.Certifications {
		add("certifications", v.ID, &p.Certifications[i])
	}
	for i, v := range p.Publications {
		add("publications", v.ID, &p.Publications[i])
	}
	seen := map[string]bool{}
	for _, s := range p.CustomSections {
		kind := map[string]string{"ENTRIES": "custom-entry", "LINES": "custom-line"}[s.Format]
		for i, v := range s.Items {
			if seen[v.ID] || v.ID == "" {
				return nil, ErrConflict
			}
			seen[v.ID] = true
			if kind != "" {
				m[kind+":"+v.ID] = detailTarget{kind, s.Title, "custom-item:" + v.ID, &s.Items[i]}
			}
		}
	}
	if duplicate {
		return nil, ErrConflict
	}
	return m, nil
}

func (t detailTarget) fields(id string) (domain.JSONObject, error) {
	kind, _, _ := strings.Cut(id, ":")
	raw, err := json.Marshal(t.row)
	if err != nil {
		return nil, err
	}
	var row domain.JSONObject
	if err := json.Unmarshal(raw, &row); err != nil {
		return nil, err
	}
	names := slices.Clone(detailTextFields(kind))
	switch kind {
	case "publication", "custom-line":
	case "certification":
		names = append(names, "year", "month", "expiryYear", "expiryMonth")
	default:
		names = append(names, "startYear", "startMonth", "endYear", "endMonth", "current")
	}
	result := domain.JSONObject{}
	for _, name := range names {
		result[name] = row[name]
	}
	return result, nil
}

func (w *documentWrite) editEntryDetails(doc *DocumentRenderContext, format ProfileUnitFormatter, edit *domain.DraftSectionAddition, out *domain.DraftSectionChoices) error {
	profile := doc.Profile
	targets, err := detailTargets(&profile)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, u := range doc.Units {
		t, ok := targets[u.ID]
		if !ok || !validBasicText(u.ID, 200) {
			continue
		}
		if seen[u.ID] {
			return ErrConflict
		}
		seen[u.ID] = true
		fields, err := t.fields(u.ID)
		if err != nil {
			return err
		}
		out.Choices = append(out.Choices, domain.DraftSectionChoice{Key: u.ID, Name: t.name + ": " + u.Label, Format: t.section, Fields: fields})
	}
	if edit == nil {
		return nil
	}
	if !seen[edit.UnitID] {
		return ErrConflict
	}
	if err := w.checkRevision(); err != nil {
		return err
	}
	before := currentCopy(w.frozen)
	if err := w.beginOwnedEdit(profile, before); err != nil {
		return err
	}
	return w.applyEntryDetails(doc, format, edit, targets[edit.UnitID], before, false)
}

// Both edits share the baseline and one history version. A skills-only
// change must not detach the draft from the shared profile.
func (w *documentWrite) applyEntryDetails(doc *DocumentRenderContext, format ProfileUnitFormatter, edit *domain.DraftSectionAddition, t detailTarget, before versionCopy, skillsChanged bool) error {
	profile := doc.Profile
	// Decode the entire merged row: some snapshot decoders reset omitted fields.
	raw, err := json.Marshal(t.row)
	if err != nil {
		return err
	}
	var row domain.JSONObject
	if err := json.Unmarshal(raw, &row); err != nil {
		return err
	}
	for name, value := range edit.Entry {
		row[name] = value
	}
	merged, err := json.Marshal(row)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(merged, t.row); err != nil {
		return ErrConflict
	}
	updated, err := json.Marshal(t.row)
	if err != nil {
		return err
	}
	if bytes.Equal(raw, updated) {
		if skillsChanged {
			return w.finish(domain.VersionCauseByHand, "Changed entry skills", w.state(), false, false)
		}
		return ErrConflict
	}
	data, err := json.Marshal(profile)
	if err != nil {
		return err
	}
	formatted, err := format(data, doc.Language)
	if err != nil {
		return err
	}
	for _, u := range formatted {
		if u.ID == edit.UnitID {
			for i := range w.units {
				if w.units[i].ID == u.ID {
					w.units[i].Label = u.Label
				}
			}
			break
		}
	}
	after := versionCopy{Own: true, Profile: &profile, Added: before.Added, Edited: slices.Clone(before.Edited)}
	if !slices.Contains(after.Added, t.mark) && !slices.Contains(after.Edited, t.mark) {
		after.Edited = append(after.Edited, t.mark)
	}
	return w.finishOwnedEdit(before, after, "Edited entry details in "+t.name, false)
}
