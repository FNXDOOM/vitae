package store

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

func validDraftCustomSection(c domain.DraftCustomSection, key string, op domain.SectionOperation) bool {
	if op == domain.CreateSection {
		if key != "" || documentTrim(c.Title) == "" || !validBasicText(c.Title, 100) {
			return false
		}
	} else if c.Title != "" || !strings.HasPrefix(key, "custom:") || len(key) == len("custom:") || !validBasicText(key, 100) {
		return false
	}
	i := c.Item
	if documentTrim(i.Title) == "" || i.ID != "" || i.OnResumes {
		return false
	}
	i.ID = "new"
	switch c.Format {
	case "ENTRIES":
		return validCustomItem(&i)
	case "LINES", "INLINE":
		// The title is the entire text of a manually added line.
		return validCustomItemWithTitleLimit(&i, 10000) && (c.Format == "LINES" || i.Link == "") && i.Details == "" && i.Subtitle == "" && !i.Current && i.StartYear == nil && i.StartMonth == nil && i.EndYear == nil && i.EndMonth == nil
	}
	return false
}

// Existing copies can contain extensions from a newer client. Refuse to
// reserialize a profile if our history representation would lose a field.
func containsSavedProfile(next, old any) bool {
	switch v := old.(type) {
	case map[string]any:
		fields, ok := next.(map[string]any)
		if !ok {
			return false
		}
		for k, value := range v {
			if n, exists := fields[k]; !exists || !containsSavedProfile(n, value) {
				return false
			}
		}
		return true
	case []any:
		list, ok := next.([]any)
		if !ok || len(list) != len(v) {
			return false
		}
		for j, value := range v {
			if !containsSavedProfile(list[j], value) {
				return false
			}
		}
		return true
	default:
		return next == old
	}
}

func customItemChoices(doc *DocumentRenderContext) ([]domain.DraftSectionChoice, error) {
	choices := []domain.DraftSectionChoice{}
	seen := map[string]bool{}
	omitted := map[string]bool{}
	for _, cut := range doc.Trimmed {
		if cut.Unit != nil {
			omitted[cut.Unit.ID] = true
		}
		if cut.UnitID != nil {
			omitted[*cut.UnitID] = true
		}
	}
	for _, s := range doc.Profile.CustomSections {
		key := "custom:" + s.ID
		if seen[key] {
			return nil, ErrConflict
		}
		seen[key] = true
		// Restore a held inline unit first: its omitted wording must not
		// collide with a second unit carrying the same section ID.
		if s.ID == "" || !validBasicText(key, 100) || len(s.Items) >= domain.MaxCustomItems || s.Format == "INLINE" && omitted["custom-inline:"+s.ID] {
			continue
		}
		name := documentTrim(s.Title)
		if name == "" {
			name = "Untitled section"
		}
		choices = append(choices, domain.DraftSectionChoice{Key: key, Name: name, Format: s.Format})
	}
	return choices, nil
}

func (w *documentWrite) beginOwnedEdit(profile snapshotProfile, before versionCopy) error {
	if before.Own {
		held, ok := validSnapshotCopyJSON(w.frozen.Raw)
		if !ok || (held.object["themes"] != nil) != w.sentCopy {
			return ErrConflict
		}
		old, ok := decodeSnapshotSchemaJSON(held.object["profile"])
		raw, err := json.Marshal(profile)
		if err != nil {
			return err
		}
		next, valid := decodeSnapshotSchemaJSON(raw)
		if !ok || !valid || !containsSavedProfile(next, old) {
			return ErrConflict
		}
	}
	return w.beginDraftParts()
}

// Only draft callers may separately reveal a hidden section after appending.
func (w *documentWrite) customSectionEdit(doc *DocumentRenderContext, op domain.SectionOperation, edit *domain.DraftSectionAddition, result *domain.DraftSectionChoices) error {
	if op == domain.AddCustomItem {
		choices, err := customItemChoices(doc)
		if err != nil {
			return err
		}
		result.Choices = choices
	}
	if edit == nil {
		return nil
	}
	if edit.Revision != result.Revision {
		return ErrConflict
	}
	if err := w.checkRevision(); err != nil {
		return err
	}
	if op == domain.AddCustomItem && !slices.ContainsFunc(result.Choices, func(c domain.DraftSectionChoice) bool { return c.Key == edit.Section && c.Format == edit.Custom.Format }) {
		return ErrConflict
	}
	return w.writeCustomItem(doc.Profile, *edit.Custom, edit.Section)
}

func (w *documentWrite) writeCustomItem(profile snapshotProfile, c domain.DraftCustomSection, key string) error {
	before := currentCopy(w.frozen)
	if err := w.beginOwnedEdit(profile, before); err != nil {
		return err
	}
	var id string
	var err error
	index := -1
	if key == "" {
		id, err = randomid.New("sec_")
		if err != nil {
			return err
		}
	} else {
		id = strings.TrimPrefix(key, "custom:")
		index = slices.IndexFunc(profile.CustomSections, func(s snapshotCustomSection) bool { return s.ID == id })
		if index < 0 || profile.CustomSections[index].Format != c.Format {
			return ErrConflict
		}
		c.Title = profile.CustomSections[index].Title
	}
	i := c.Item
	i.ID, err = randomid.New("item_")
	if err != nil {
		return err
	}
	i.OnResumes = true
	i.Title = documentTrim(i.Title)
	s := domain.CustomSection{CustomHeading: domain.CustomHeading{ID: id, Title: documentTrim(c.Title), Format: c.Format, CountsAs: "EXTRA_ACTIVITIES"}, Items: []domain.CustomItem{i}}
	units := CustomSectionUnits(s)
	// Manual entry labels preserve the title, including titles longer than
	// the 200-unit limit imposed on generated labels.
	if len(units) != 1 || !validBasicText(units[0].Label, 3000) || !validBasicText(units[0].Text, 10000) {
		return ErrValidation
	}
	units[0].Text = cleanUnitText(units[0].ID, units[0].Text)
	var section snapshotCustomSection
	raw, err := json.Marshal(s)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, &section); err != nil {
		return err
	}
	profile.CustomSections = slices.Clone(profile.CustomSections)
	added := slices.Clone(before.Added)
	detail := "Added a section of its own: " + s.Title
	if index < 0 {
		profile.CustomSections = append(profile.CustomSections, section)
		added = append(added, "custom:"+id)
		w.units = append(w.units, units[0])
	} else {
		detail = "Added an item to " + s.Title
		held := &profile.CustomSections[index]
		held.Items = append(slices.Clone(held.Items), section.Items[0])
		if err := w.insertSectionUnit(profile, key, units[0]); err != nil {
			return err
		}
	}
	after := versionCopy{Own: true, Profile: &profile, Edited: before.Edited, Added: append(added, "custom-item:"+i.ID)}
	return w.finishOwnedEdit(before, after, detail, false)
}

func (w *documentWrite) finishOwnedEdit(before, after versionCopy, detail string, trimChanged bool) error {
	if err := w.restoreApplication(&after, false, nil); err != nil {
		return err
	}
	raw, err := json.Marshal(w.units)
	if err != nil || len(raw)+len(w.frozen.Raw)+len(w.rawTrimmed.Raw) > 16<<20 || rewriteUnits(raw) == nil {
		return ErrConflict
	}
	state := w.state()
	state["copyBefore"], state["copy"] = before, after
	return w.finish(domain.VersionCauseByHand, detail, state, true, trimChanged)
}

func (w *documentWrite) insertSectionUnit(profile snapshotProfile, key string, unit domain.DocumentUnit) error {
	targets := profile.resumeTargets()
	at := len(w.units)
	for j, held := range w.units {
		if held.ID == unit.ID {
			if !strings.HasPrefix(unit.ID, "custom-inline:") {
				return ErrConflict
			}
			text := unit.Text
			if existing := documentTrim(held.Text); existing != "" {
				text = existing + "\n" + text
			}
			if !validBasicText(text, 50000) {
				return ErrConflict
			}
			w.units[j].Text = text
			return nil
		}
		if targets[held.ID].key == key {
			at = j + 1
		}
	}
	w.units = slices.Insert(w.units, at, unit)
	return nil
}
