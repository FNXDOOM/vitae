package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type askedState struct {
	domain.AskedSkills
	profilePreferences
	dismissed, notHere []string
}

// Profile.settings stores each preference as text, including JSON lists.
// Refuse to overwrite a malformed list with an empty one.
func preferenceKeys(raw json.RawMessage) ([]string, error) {
	if raw == nil {
		return []string{}, nil
	}
	var text string
	var values []any
	if json.Unmarshal(raw, &text) != nil || json.Unmarshal([]byte(text), &values) != nil || values == nil || !snapshotSchemaStringList(values) {
		return nil, ErrConflict
	}
	keys := make([]string, len(values))
	for i, v := range values {
		keys[i] = v.(string)
	}
	return keys, nil
}

func (s *Store) loadAskedSkills(ctx context.Context, tx *sql.Tx, profile string, now time.Time) (askedState, error) {
	var state askedState
	prefs, err := s.profilePreferences(ctx, tx, profile)
	if err != nil {
		return state, err
	}
	state.profilePreferences = prefs
	state.ProfileID = profile
	state.dismissed, err = preferenceKeys(prefs.settings["gapsDismissed"])
	if err != nil {
		return state, err
	}
	state.notHere, err = preferenceKeys(prefs.settings["gapsNotHere"])
	if err != nil {
		return state, err
	}
	hidden, listed := map[string]bool{}, map[string]bool{}
	for _, key := range state.dismissed {
		hidden[key] = true
	}
	sources, err := s.demandSources(ctx, tx, profile, now, hidden)
	if err != nil {
		return state, err
	}
	// Languages are shared; skills and work history belong to one profile.
	names, err := querySnapshotRows(ctx, s, tx, `SELECT name FROM "Skill" WHERE "profileId"=? UNION ALL SELECT name FROM "Language"`, []any{profile}, func(row rowScanner) (string, error) {
		var name string
		err := row.Scan(&name)
		return name, err
	})
	if err != nil {
		return state, err
	}
	for _, name := range names {
		listed[skillKey(name)] = true
	}
	var gaps []string
	state.Postings, state.Items, gaps = countDemand(sources, listed, hidden)
	type roleChoiceState struct {
		domain.AskedRole
		revision time.Time
	}
	// Same recency rule as the web role prompt, independent of manual order.
	roles, err := querySnapshotRows(ctx, s, tx, `SELECT id,role,company,"updatedAt"
		FROM "Experience" WHERE "profileId"=? AND NOT volunteering
		ORDER BY "current" DESC, COALESCE("endYear"*12+COALESCE("endMonth",0),-1) DESC,
		COALESCE("startYear"*12+COALESCE("startMonth",0),-1) DESC,sort,id LIMIT 1001`, []any{profile}, func(row rowScanner) (roleChoiceState, error) {
		var r roleChoiceState
		var title, company string
		var updated timestamp
		err := row.Scan(&r.ID, &title, &company, &updated)
		r.revision = updated.Time.UTC()
		r.Label = roleChoice(profile, r.ID, title, company, r.revision).Label
		return r, err
	})
	if err != nil {
		return state, err
	}
	if len(roles) > 1000 {
		return state, ErrConflict
	}
	skipped := map[string]bool{}
	for _, key := range state.notHere {
		skipped[key] = true
	}
	state.Roles = make([]domain.AskedRole, len(roles))
	clocks := make([]time.Time, len(roles))
	for i, r := range roles {
		for _, gap := range gaps {
			if !skipped[r.ID+" "+gap] {
				r.PromptKey = gap
				break
			}
		}
		state.Roles[i], clocks[i] = r.AskedRole, r.revision
	}
	// Bind Undo to current settings and additions to current role revisions.
	// Never expose role bullets, application ids, or the saved dismissal lists.
	payload, err := json.Marshal([]any{state.AskedSkills, clocks, state.dismissed, state.notHere, prefs.updated.Time.UTC()})
	if err != nil {
		return state, err
	}
	state.Revision = auth.HashToken("asked-skills:" + string(payload))
	return state, nil
}

func (s *Store) ProfileAskedSkills(ctx context.Context, profile string, now time.Time) (domain.AskedSkills, error) {
	var state askedState
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		state, err = s.loadAskedSkills(ctx, tx, profile, now)
		return err
	})
	return state.AskedSkills, err
}

func (s *Store) ChangeAskedSkill(ctx context.Context, token, profile, key string, edit domain.AskedSkillEdit, now time.Time) (bool, error) {
	return s.applicationWrite(ctx, token, profile, "", key, "askedSkills", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		state, err := s.loadAskedSkills(ctx, tx, profile, now)
		if err != nil {
			return err
		}
		if edit.Revision != state.Revision {
			return ErrConflict
		}
		var name string
		for _, item := range state.Items {
			if item.Key == edit.Key && !item.Covered {
				name = item.Name
				break
			}
		}
		if name == "" && (edit.Action == "ADD" || edit.On) {
			return ErrConflict
		}
		if edit.RoleID != "" {
			i := slices.IndexFunc(state.Roles, func(r domain.AskedRole) bool { return r.ID == edit.RoleID })
			if i < 0 || (edit.Action == "NOT_HERE" && edit.On && state.Roles[i].PromptKey != edit.Key) {
				return ErrConflict
			}
		}
		setting, value, values := "gapsDismissed", edit.Key, state.dismissed
		switch edit.Action {
		case "ADD":
			return s.addAskedSkill(ctx, tx, profile, name, edit, now)
		case "NOT_HERE":
			if edit.RoleID == "" {
				return ErrValidation
			}
			setting, value, values = "gapsNotHere", edit.RoleID+" "+edit.Key, state.notHere
		case "HIDE":
		default:
			return ErrValidation
		}
		if slices.Contains(values, value) == edit.On {
			return ErrConflict
		}
		if edit.On {
			values = append(values, value)
		} else {
			values = slices.DeleteFunc(values, func(v string) bool { return v == value })
		}
		encoded, err := json.Marshal(values)
		if err != nil {
			return err
		}
		state.settings[setting], err = json.Marshal(string(encoded))
		if err != nil {
			return err
		}
		return s.savePreferences(ctx, tx, profile, state.profilePreferences, now)
	})
}

func (s *Store) addAskedSkill(ctx context.Context, tx *sql.Tx, profile, name string, edit domain.AskedSkillEdit, now time.Time) error {
	did := documentTrim(edit.Did)
	if !validBasicText(name, 100) || strings.ContainsAny(name, "\r\n") || !validBasicText(did, 500) {
		return ErrValidation
	}
	link := skillLinkChange{entryID: edit.RoleID, name: name, attached: true}
	if edit.RoleID == "" {
		_, err := s.resolveProfileSkill(ctx, tx, profile, link, now)
		return err
	}
	if err := s.changeSkillLink(ctx, tx, profile, experienceLinksTable, link, now); err != nil {
		return err
	}
	if did == "" {
		return nil
	}
	var text string
	var updated timestamp
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT bullets,"updatedAt" FROM "Experience" WHERE "profileId"=? AND id=?`), profile, edit.RoleID).Scan(&text, &updated); err != nil {
		return err
	}
	text = strings.TrimRightFunc(text, func(r rune) bool { return r == '\ufeff' || r != '\u0085' && unicode.IsSpace(r) })
	if text != "" {
		text += "\n"
	}
	text += did
	if !validBasicText(text, 10000) {
		return ErrConflict
	}
	return checkProfileInsert(tx.ExecContext(ctx, s.rebind(`UPDATE "Experience" SET bullets=?,"updatedAt"=? WHERE "profileId"=? AND id=?`),
		text, timestampArg(s.dialect, nextEntryRevision(now, updated.Time)), profile, edit.RoleID))
}
