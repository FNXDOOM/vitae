package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Missing metadata means a legacy version. An explicit null, by contrast,
// clears the selection or the omitted parts.
type versionState struct {
	trimmed          []domain.TrimmedEntry
	hasTrimmed       bool
	skills           *map[string][]string
	hasSkills        bool
	copy, copyBefore *versionCopy
}

type versionCopy struct {
	Own            bool             `json:"own"`
	Profile        *snapshotProfile `json:"profile,omitempty"`
	Edited         []string         `json:"edited"`
	Added          []string         `json:"added"`
	invalidProfile bool
}

func readVersionCopy(raw json.RawMessage) (*versionCopy, bool) {
	if raw == nil {
		return nil, true
	}
	value, ok := decodeSnapshotSchemaJSON(raw)
	object, objectOK := value.(map[string]any)
	if !ok || !objectOK || !snapshotSchemaRequired(object, "own", snapshotSchemaBoolean) ||
		!snapshotSchemaOptional(object, "edited", snapshotSchemaStringList) ||
		!snapshotSchemaOptional(object, "added", snapshotSchemaStringList) {
		return nil, false
	}
	copy := &versionCopy{Own: object["own"].(bool), Edited: snapshotSchemaStringValues(object["edited"]), Added: snapshotSchemaStringValues(object["added"])}
	if _, exists := object["profile"]; exists {
		profile, _, _, valid := readExistingSnapshot(jsonColumn{Raw: raw, Valid: true})
		if valid {
			copy.Profile = &profile
		} else {
			copy.invalidProfile = true
		}
	}
	return copy, true
}

func readVersionState(column jsonColumn) versionState {
	var raw map[string]json.RawMessage
	if !column.Valid || json.Unmarshal(column.Raw, &raw) != nil {
		return versionState{}
	}
	var state versionState
	var ok bool
	if state.copy, ok = readVersionCopy(raw["copy"]); !ok {
		return versionState{}
	}
	if state.copyBefore, ok = readVersionCopy(raw["copyBefore"]); !ok {
		return versionState{}
	}
	if data, exists := raw["skillsOf"]; exists {
		state.hasSkills = true
		if string(data) != "null" {
			value, ok := decodeSnapshotSchemaJSON(data)
			if !ok || !validSnapshotSkillsOfSchema(value) {
				return versionState{}
			}
			state.skills = snapshotSchemaSkillsOfMap(value)
		}
	}
	if data, exists := raw["trimmed"]; exists {
		state.trimmed = domain.ParseTrimmedEntries(data)
		var list []json.RawMessage
		state.hasTrimmed = state.trimmed != nil || (json.Unmarshal(data, &list) == nil && len(list) == 0)
	}
	return state
}

// Older versions have no explicit trimming state. Only clear omissions
// whose entire content is back in the selected version.
func remainingCuts(cuts []domain.TrimmedEntry, units []domain.DocumentUnit) []domain.TrimmedEntry {
	texts := make(map[string]string, len(units))
	for _, u := range units {
		texts[u.ID] = u.Text
	}
	var result []domain.TrimmedEntry
	for _, cut := range cuts {
		if cut.Unit != nil {
			if _, found := texts[cut.Unit.ID]; !found {
				result = append(result, cut)
			}
			continue
		}
		text, found := texts[*cut.UnitID]
		for _, line := range *cut.Lines {
			if !found || !strings.Contains(text, line) {
				result = append(result, cut)
				break
			}
		}
	}
	return result
}

// Only versions that changed a profile copy contain it. In chronological
// order use the last copy up to the target, or the first later copyBefore.
func (w *documentWrite) copyAt(target string) (*versionCopy, error) {
	rows, err := w.tx.QueryContext(w.ctx, w.s.rebind(`SELECT id,"createdAt",state FROM "DocumentVersion"
		WHERE "documentId"=? ORDER BY "createdAt"`), w.request.DocumentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var previous time.Time
	var selected *versionCopy
	after := false
	for rows.Next() {
		var id string
		var created timestamp
		var state jsonColumn
		if err = rows.Scan(&id, &created, &state); err != nil {
			return nil, err
		}
		if created.Time.Equal(previous) {
			return nil, ErrConflict
		}
		previous = created.Time
		if !after {
			if c := readVersionState(state).copy; c != nil {
				selected = c
			}
			after = id == target
		} else if selected == nil {
			selected = readVersionState(state).copyBefore
		}
	}
	return selected, rows.Err()
}

func currentCopy(frozen jsonColumn) versionCopy {
	profile, edited, added, own := readExistingSnapshot(frozen)
	if !own {
		return versionCopy{Edited: []string{}, Added: []string{}}
	}
	return versionCopy{Own: true, Profile: &profile, Edited: edited, Added: added}
}

var errAlreadyCurrent = errors.New("version is already current")

func (w *documentWrite) restore() error {
	target := w.request.Change.VersionID
	var raw, state jsonColumn
	var created timestamp
	err := w.row(`SELECT units,state,"createdAt" FROM "DocumentVersion" WHERE id=? AND "documentId"=?`, target, w.request.DocumentID).Scan(&raw, &state, &created)
	if err != nil {
		return notFoundOrWrap("document version", err)
	}
	units := rewriteUnits(raw.Raw)
	if units == nil {
		return ErrConflict
	}
	saved := readVersionState(state)
	if state.Valid && !snapshotRawNull(state.Raw) {
		var fields domain.JSONObject
		if json.Unmarshal(state.Raw, &fields) != nil ||
			fields["skillsOf"] != nil && !saved.hasSkills ||
			fields["copy"] != nil && saved.copy == nil ||
			fields["copyBefore"] != nil && saved.copyBefore == nil {
			return ErrConflict
		}
		if cuts := fields["trimmed"]; cuts != nil && (!saved.hasTrimmed || !knownDocumentData(raw.Raw, units, jsonColumn{Valid: true, Raw: cuts}, saved.trimmed)) {
			return ErrConflict
		}
	}
	trimmed := saved.trimmed
	if !saved.hasTrimmed {
		trimmed = remainingCuts(w.trimmed, units)
	}
	trimChanged := !reflect.DeepEqual(trimmed, w.trimmed)
	var copy *versionCopy
	var before versionCopy
	skillsChanged := false
	if w.request.Kind == domain.DocumentKindResume {
		copy, err = w.copyAt(target)
		if err != nil {
			return err
		}
		before = currentCopy(w.frozen)
		if reflect.DeepEqual(copy, &before) {
			copy = nil
		}
		skillsChanged = saved.hasSkills && !reflect.DeepEqual(w.layout.SkillsOf, saved.skills)
	}
	unitsChanged := !reflect.DeepEqual(w.units, units)
	if !unitsChanged && !trimChanged && copy == nil && !skillsChanged {
		return errAlreadyCurrent
	}

	// Preserve changes made before the editor started keeping full state,
	// including a restore that changes only the selected skills.
	latest := w.latestState
	needsTrimmed := trimChanged
	if latest.hasTrimmed {
		needsTrimmed = !reflect.DeepEqual(latest.trimmed, w.trimmed)
	}
	needsSkills := skillsChanged && (!latest.hasSkills || !reflect.DeepEqual(latest.skills, w.layout.SkillsOf))
	if !reflect.DeepEqual(w.latestUnits, w.units) || needsTrimmed || needsSkills {
		if err = w.save(domain.VersionCauseBeforeRestore, "", w.state()); err != nil {
			return err
		}
	}
	if copy != nil || skillsChanged {
		if err = w.restoreApplication(copy, skillsChanged, saved.skills); err != nil {
			return err
		}
	}
	w.units, w.trimmed = units, trimmed
	next := w.state()
	if copy != nil {
		if after := currentCopy(w.frozen); !reflect.DeepEqual(after, before) {
			next["copy"], next["copyBefore"] = after, before
		}
	}
	if w.groupBaseline.After(w.versionTime) {
		w.versionTime = w.groupBaseline
	}
	return w.finish(domain.VersionCauseRestored, created.Time.UTC().Format("2006-01-02T15:04:05.000Z"), next, unitsChanged, trimChanged)
}

func (w *documentWrite) restoreApplication(copy *versionCopy, skillsChanged bool, skills *map[string][]string) error {
	query := `UPDATE "Application" SET "updatedAt"=?`
	args := []any{timestampArg(w.s.dialect, nextEntryRevision(w.now, w.appRevision.Time))}
	if copy != nil {
		raw, err := w.s.restoreCopy(w.ctx, w.tx, w.request.ProfileID, w.frozen, *copy)
		if err != nil {
			return err
		}
		w.frozen = raw
		var value any
		if raw.Valid {
			value = string(raw.Raw)
		}
		query += `,frozen=` + w.s.jsonPlaceholder()
		args = append(args, value)
	}
	if skillsChanged {
		if !w.ownLayout {
			own, _, _, err := w.s.loadSnapshotProfileSettingsTx(w.ctx, w.tx, w.request.ProfileID)
			if err != nil {
				return err
			}
			w.layout = own.ResumeSections
		}
		w.layout.SkillsOf = skills
		// A skills restore must preserve layout extensions used by other clients.
		var raw []byte
		var err error
		if w.ownLayout {
			var fields domain.JSONObject
			if json.Unmarshal(w.sections.Raw, &fields) != nil {
				return ErrConflict
			}
			delete(fields, "skillsOf")
			if skills != nil {
				fields["skillsOf"], err = json.Marshal(skills)
				if err != nil {
					return err
				}
			}
			raw, err = json.Marshal(fields)
		} else {
			raw, err = json.Marshal(w.layout)
		}
		if err != nil {
			return err
		}
		query += `,sections=` + w.s.jsonPlaceholder()
		args = append(args, string(raw))
	}
	return checkProfileInsert(w.exec(query+` WHERE id=?`, append(args, w.request.ApplicationID)...))
}

// A draft can follow its live profile again. A sent document keeps the
// original paper, themes, date format and other delivery settings.
func (s *Store) restoreCopy(ctx context.Context, tx *sql.Tx, profileID string, frozen jsonColumn, copy versionCopy) (jsonColumn, error) {
	if copy.invalidProfile {
		return jsonColumn{}, ErrConflict
	}
	current, valid := validSnapshotCopyJSON(frozen.Raw)
	if !valid {
		if frozen.Valid && string(frozen.Raw) != "null" {
			return jsonColumn{}, ErrConflict
		}
		current.object = map[string]json.RawMessage{}
	}
	object := current.object
	if !copy.Own && (object["themes"] == nil || object["paper"] == nil || object["dateFormat"] == nil) {
		return jsonColumn{}, nil
	}
	if copy.Profile == nil {
		settings, headline, summary, err := s.loadSnapshotProfileSettingsTx(ctx, tx, profileID)
		if err != nil {
			return jsonColumn{}, err
		}
		profile, err := s.loadSnapshotProfileTx(ctx, tx, profileID, headline, summary, settings)
		if err != nil {
			return jsonColumn{}, err
		}
		copy.Profile = &profile
	}
	for key, value := range map[string]any{"profile": copy.Profile, "edited": copy.Edited, "added": copy.Added} {
		raw, err := json.Marshal(value)
		if err != nil {
			return jsonColumn{}, err
		}
		object[key] = raw
	}
	raw, err := json.Marshal(object)
	if err != nil {
		return jsonColumn{}, err
	}
	if _, ok := validSnapshotCopyJSON(raw); !ok {
		return jsonColumn{}, ErrConflict
	}
	return jsonColumn{Valid: true, Raw: raw}, nil
}
