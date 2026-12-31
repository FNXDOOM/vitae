package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type sectionState struct {
	domain.ResumeSections
	prefs       profilePreferences
	layout      snapshotSectionLayout
	raw         map[string]json.RawMessage
	draft       *DocumentRenderContext
	skillsScope string
}

// Use the same content and column assignments as the base PDF. Never expose
// personal entries, deleted section IDs or per-entry skill choices to the editor.
func (s *Store) sectionState(ctx context.Context, tx *sql.Tx, profile string) (sectionState, error) {
	var state sectionState
	prefs, err := s.profilePreferences(ctx, tx, profile)
	if err != nil {
		return state, err
	}
	state.prefs = prefs
	state.raw = map[string]json.RawMessage{}
	if encoded, ok := prefs.settings["resumeSections"]; ok {
		var text string
		if json.Unmarshal(encoded, &text) != nil || json.Unmarshal([]byte(text), &state.raw) != nil {
			return state, ErrConflict
		}
		if _, valid := validSnapshotSectionLayoutJSON([]byte(text)); !valid {
			return state, ErrConflict
		}
	}
	own, headline, summary, err := s.loadSnapshotProfileSettingsTx(ctx, tx, profile)
	if err != nil {
		return state, err
	}
	theme, err := s.snapshotBaseThemeTx(ctx, tx, &own)
	if err != nil {
		return state, err
	}
	settings, err := s.loadSnapshotSettingsTx(ctx, tx)
	if err != nil {
		return state, err
	}
	doc := DocumentRenderContext{Language: own.ResumeLanguage, profileOrders: own}
	doc.Layout.IncludeReferences = settingFlag(settings, "includeRefs", false)
	doc.Profile, err = s.loadSnapshotProfileTx(ctx, tx, profile, headline, summary, own)
	if err != nil {
		return state, err
	}
	doc.prepareBaseResume()
	doc.Layout.Sections = own.ResumeSections
	doc.Layout.Theme = theme
	doc.Layout.EntrySkills = settingFlag(settings, "entrySkills", true)
	if err := state.project(profile, &doc, false); err != nil {
		return state, err
	}
	revision, err := resumeRevision(profile, prefs)
	if err != nil {
		return state, err
	}
	data, err := json.Marshal([]any{revision, state.ResumeSections})
	if err != nil {
		return state, err
	}
	state.Revision = auth.HashToken("resume-sections:" + string(data))
	return state, nil
}

// The base editor includes empty custom sections. A tailored résumé can only
// rearrange sections it already contains, including hidden ones.
func (state *sectionState) project(profile string, doc *DocumentRenderContext, tailored bool) error {
	filled := doc.resumeEntries()
	names := labelsForPrintLanguage(doc.Language).titles
	side := map[string]bool{"skills": true, "languages": true}
	custom := []string{}
	customNames := map[string]string{}
	for _, section := range doc.Profile.CustomSections {
		k := "custom:" + section.ID
		if tailored && len(filled[k]) == 0 {
			continue
		}
		if snapshotSchemaLength(k) > 100 {
			return ErrConflict
		}
		custom = append(custom, k)
		side[k] = section.Format == "INLINE"
		customNames[k] = documentTrim(section.Title)
		if customNames[k] == "" {
			customNames[k] = "Untitled section"
		}
	}
	layout := doc.Layout.Sections
	// Expand missing defaults before moving, preserving slots for Profile-only
	// rows, empty sections and custom sections which might be restored later.
	layout.Order = resumeOrder(layout.Order, custom)
	state.layout = layout
	state.ProfileID = profile
	state.Addresses = layout.Links == "ADDRESS"
	state.EntrySkills = doc.Layout.EntrySkills
	if layout.EntrySkills != nil {
		state.EntrySkills = *layout.EntrySkills
	}
	style := doc.Layout.Theme.Layout
	state.Split = (!tailored || *doc.FollowThemeLayout) && (style == "SPLIT" || style == "SPLIT_END" || style == "COLUMNS")
	state.Rows = []domain.ResumeSectionRow{}
	for _, key := range layout.Order {
		name, isCustom := customNames[key]
		if !isCustom {
			if _, ok := filled[key]; !ok || !slices.Contains(builtInSectionOrder, key) {
				continue
			}
			name = names[key]
		}
		row := domain.ResumeSectionRow{Key: key, Name: name, Sidebar: state.Split && side[key], Hidden: slices.Contains(layout.Off, key)}
		if layout.Titles != nil {
			row.Title = documentTrim((*layout.Titles)[key])
		}
		state.Rows = append(state.Rows, row)
	}
	return nil
}

func (s *Store) ResumeSections(ctx context.Context, token, profile string, now time.Time) (domain.ResumeSections, error) {
	var result domain.ResumeSections
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, token, now, false); err != nil {
			return err
		}
		state, err := s.sectionState(ctx, tx, profile)
		result = state.ResumeSections
		return err
	})
	return result, err
}

func (state *sectionState) apply(edit domain.ResumeSectionEdit) error {
	layout := state.layout
	fields := state.raw
	set := func(key string, value any) { fields[key], _ = json.Marshal(value) }
	if fields["order"] == nil {
		set("order", layout.Order)
	}
	switch edit.Action {
	case "SHOW_SKILLS", "HIDE_SKILLS":
		set("entrySkills", edit.Action == "SHOW_SKILLS")
	case "ADDRESS":
		set("links", "ADDRESS")
	case "LABEL":
		delete(fields, "links")
	default:
		i := slices.IndexFunc(state.Rows, func(row domain.ResumeSectionRow) bool { return row.Key == edit.Section })
		if i < 0 {
			return ErrValidation
		}
		row := state.Rows[i]
		switch edit.Action {
		case "TITLE":
			if !slices.Contains(builtInSectionOrder, row.Key) || snapshotSchemaLength(edit.Title) > 100 || strings.ContainsRune(edit.Title, 0) {
				return ErrValidation
			}
			titles := map[string]string{}
			if layout.Titles != nil {
				titles = *layout.Titles
			}
			delete(titles, row.Key)
			if title := documentTrim(edit.Title); title != "" {
				titles[row.Key] = title
			}
			set("titles", titles)
		case "SHOW", "HIDE":
			off := []string{}
			for _, k := range layout.Off {
				if k != row.Key {
					off = append(off, k)
				}
			}
			if edit.Action == "HIDE" {
				off = append(off, row.Key)
			}
			set("off", off)
		case "UP", "DOWN":
			if row.Hidden {
				return ErrValidation
			}
			step := 1
			if edit.Action == "UP" {
				step = -1
			}
			for j := i + step; j >= 0 && j < len(state.Rows); j += step {
				other := state.Rows[j]
				if other.Hidden || other.Sidebar != row.Sidebar {
					continue
				}
				a, b := slices.Index(layout.Order, row.Key), slices.Index(layout.Order, other.Key)
				layout.Order[a], layout.Order[b] = layout.Order[b], layout.Order[a]
				set("order", layout.Order)
				return nil
			}
			return ErrValidation
		default:
			return ErrValidation
		}
	}
	return nil
}

func (s *Store) ChangeResumeSections(ctx context.Context, token, profile, key string, edit domain.ResumeSectionEdit, now time.Time) (bool, error) {
	return s.applicationWrite(ctx, token, profile, "", key, "resumeSections", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		if err := s.checkResumeEdit(ctx, tx, profile); err != nil {
			return err
		}
		state, err := s.sectionState(ctx, tx, profile)
		if err != nil {
			return err
		}
		if state.Revision != edit.Revision {
			return ErrConflict
		}
		if err := state.apply(edit); err != nil {
			return err
		}
		raw, err := json.Marshal(state.raw)
		if err != nil {
			return err
		}
		if _, ok := validSnapshotSectionLayoutJSON(raw); !ok {
			return ErrConflict
		}
		state.prefs.settings["resumeSections"], err = json.Marshal(string(raw))
		if err != nil {
			return err
		}
		return s.savePreferences(ctx, tx, profile, state.prefs, now)
	})
}
