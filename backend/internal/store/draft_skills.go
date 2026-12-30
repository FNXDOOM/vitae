package store

import (
	"encoding/json"
	"slices"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func validSelection(ids []string, limit int) bool {
	if ids == nil || len(ids) > limit {
		return false
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || !validBasicText(id, 200) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// An empty override hides the line. The full original order follows the entry.
func (w *documentWrite) entrySkills(state sectionState, edit *domain.DraftSectionAddition, out *domain.DraftSectionChoices, format ProfileUnitFormatter) error {
	doc := state.draft
	details, err := detailTargets(&doc.Profile)
	if err != nil {
		return err
	}
	names := map[string]string{}
	for _, s := range doc.Profile.Skills {
		if _, ok := names[s.ID]; ok {
			return ErrConflict
		}
		names[s.ID] = s.Name
	}
	targets := doc.Profile.resumeTargets()
	overrides := map[string][]string{}
	if state.layout.SkillsOf != nil {
		for k, v := range *state.layout.SkillsOf {
			overrides[k] = v
		}
	}
	seen := map[string]bool{}
	for _, u := range doc.Units {
		if seen[u.ID] {
			return ErrConflict
		}
		seen[u.ID] = true
	}
	for _, u := range doc.Units {
		ids := targets[u.ID].skills
		if len(ids) == 0 {
			continue
		}
		if !validBasicText(u.ID, 200) || !validSelection(ids, 200) {
			return ErrConflict
		}
		options := []domain.DraftSectionChoice{}
		for _, id := range ids {
			if documentTrim(names[id]) == "" {
				return ErrConflict
			}
			options = append(options, domain.DraftSectionChoice{Key: id, Name: names[id]})
		}
		selected, exists := overrides[u.ID]
		if !exists {
			selected = ids
		} else {
			filtered := []string{}
			for _, id := range selected {
				if slices.Contains(ids, id) && !slices.Contains(filtered, id) {
					filtered = append(filtered, id)
				}
			}
			selected = filtered
		}
		if edit == nil {
			choices, _ := json.Marshal(options)
			current, _ := json.Marshal(selected)
			out.Choices = append(out.Choices, domain.DraftSectionChoice{Key: u.ID, Name: "Skills: " + u.Label, Format: "SKILLS", Fields: domain.JSONObject{"options": choices, "selected": current}})
			continue
		}
		if u.ID != edit.UnitID {
			continue
		}
		for _, id := range edit.Selection {
			if !slices.Contains(ids, id) {
				return ErrValidation
			}
		}
		if slices.Equal(edit.Selection, selected) {
			if edit.SkillsRevision != "" {
				return w.editEntryDetails(doc, format, edit, out)
			}
			return ErrConflict
		}
		if err := w.checkRevision(); err != nil {
			return err
		}
		// Materialize the complete inherited layout, including extension fields.
		if !w.ownLayout {
			if state.raw["order"] == nil {
				state.raw["order"] = json.RawMessage(`[]`)
			}
			w.sections.Raw, _ = json.Marshal(state.raw)
			w.ownLayout = true
			w.layout = state.layout
		}
		var before versionCopy
		if edit.SkillsRevision != "" {
			before = currentCopy(w.frozen)
			err = w.beginOwnedEdit(doc.Profile, before)
		} else {
			err = w.beginDraftParts()
		}
		if err != nil {
			return err
		}
		if slices.Equal(edit.Selection, ids) {
			delete(overrides, u.ID)
		} else {
			overrides[u.ID] = edit.Selection
		}
		var next *map[string][]string
		if len(overrides) > 0 {
			next = &overrides
		}
		if err := w.restoreApplication(nil, true, next); err != nil {
			return err
		}
		if edit.SkillsRevision != "" {
			return w.applyEntryDetails(doc, format, edit, details[u.ID], before, true)
		}
		return w.finish(domain.VersionCauseByHand, "Changed entry skills", w.state(), false, false)
	}
	if edit != nil {
		return ErrConflict
	}
	return nil
}
