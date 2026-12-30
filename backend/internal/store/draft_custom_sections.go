package store

import (
	"encoding/json"
	"slices"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

func validDraftCustomSection(c domain.DraftCustomSection) bool {
	i := c.Item
	if documentTrim(c.Title) == "" || !validBasicText(c.Title, 100) || documentTrim(i.Title) == "" || i.ID != "" || i.OnResumes {
		return false
	}
	i.ID = "new"
	if !validCustomItem(&i) {
		return false
	}
	switch c.Format {
	case "ENTRIES":
		return validBasicText(i.Title, 200)
	case "LINES", "INLINE":
		return (c.Format == "LINES" || i.Link == "") && i.Details == "" && i.Subtitle == "" && !i.Current && i.StartYear == nil && i.StartMonth == nil && i.EndYear == nil && i.EndMonth == nil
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

func (w *documentWrite) createCustomSection(profile snapshotProfile, c domain.DraftCustomSection) error {
	before := currentCopy(w.frozen)
	if before.Own {
		held, ok := validSnapshotCopyJSON(w.frozen.Raw)
		if !ok || held.object["themes"] != nil {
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
	if err := w.beginDraftParts(); err != nil {
		return err
	}
	id, err := randomid.New("sec_")
	if err != nil {
		return err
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
	if len(units) != 1 || !validGeneratedUnits(units) {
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
	profile.CustomSections = append(slices.Clone(profile.CustomSections), section)
	after := versionCopy{Own: true, Profile: &profile, Edited: before.Edited, Added: append(slices.Clone(before.Added), "custom:"+id, "custom-item:"+i.ID)}
	if err := w.restoreApplication(&after, false, nil); err != nil {
		return err
	}
	w.units = append(w.units, units[0])
	raw, err = json.Marshal(w.units)
	if err != nil || len(raw)+len(w.frozen.Raw)+len(w.rawTrimmed.Raw) > 16<<20 || rewriteUnits(raw) == nil {
		return ErrConflict
	}
	state := w.state()
	state["copyBefore"], state["copy"] = before, after
	return w.finish(domain.VersionCauseByHand, "Added a section of its own: "+s.Title, state, true, false)
}
