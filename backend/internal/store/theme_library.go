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
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// Themes are shared. Bind the revision to both the complete catalog and
// the selected profile's preferences, including unrelated preference edits.
type ThemeLibrary struct {
	ProfileID string             `json:"profileId"`
	Revision  string             `json:"revision"`
	BaseID    string             `json:"baseId"`
	Themes    []snapshotTheme    `json:"themes"`
	Fonts     []domain.PDFChoice `json:"fonts"`
}

func (s *Store) themeLibraryTx(ctx context.Context, tx *sql.Tx, profile string) (ThemeLibrary, profilePreferences, error) {
	data := ThemeLibrary{ProfileID: profile, Themes: []snapshotTheme{}, Fonts: pdfFonts(), BaseID: "editorial"}
	prefs, err := s.profilePreferences(ctx, tx, profile)
	if err != nil {
		return data, prefs, err
	}
	var base string
	_ = json.Unmarshal(prefs.settings["baseThemeId"], &base)
	rows, err := tx.QueryContext(ctx, `SELECT `+snapshotThemeColumns+` FROM "Theme" ORDER BY "builtIn" DESC,"createdAt",id`)
	if err != nil {
		return data, prefs, err
	}
	defer rows.Close()
	for rows.Next() {
		theme, _, err := scanSnapshotTheme(rows)
		if err != nil {
			return data, prefs, err
		}
		if !pdfResourceID.MatchString(theme.ID) {
			continue
		}
		if theme.ID == base {
			data.BaseID = base
		}
		data.Themes = append(data.Themes, theme)
	}
	if err := rows.Err(); err != nil {
		return data, prefs, err
	}
	revision, err := resumeRevision(profile, prefs)
	if err != nil {
		return data, prefs, err
	}
	raw, err := json.Marshal(data.Themes)
	if err != nil {
		return data, prefs, err
	}
	data.Revision = auth.HashToken("theme-library:" + revision + ":" + string(raw))
	return data, prefs, nil
}

func (s *Store) ThemeLibrary(ctx context.Context, token, profile string, now time.Time) (ThemeLibrary, error) {
	var data ThemeLibrary
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, token, now, false); err != nil {
			return err
		}
		var err error
		data, _, err = s.themeLibraryTx(ctx, tx, profile)
		return err
	})
	return data, err
}

// Files carry only the look. Neither the local identifier nor built-in
// status can be supplied by a client. Older files inherit the print defaults.
func themeLook(raw []byte, fromFile bool) (snapshotTheme, error) {
	var fields domain.JSONObject
	if json.Unmarshal(raw, &fields) != nil {
		return snapshotTheme{}, ErrValidation
	}
	template, _ := json.Marshal(snapshotTheme{})
	var allowed domain.JSONObject
	if err := json.Unmarshal(template, &allowed); err != nil {
		return snapshotTheme{}, err
	}
	delete(allowed, "id")
	delete(allowed, "builtIn")
	if !fromFile && len(fields) != len(allowed) {
		return snapshotTheme{}, ErrValidation
	}
	for k, v := range fields {
		if allowed[k] == nil || string(v) == "null" {
			return snapshotTheme{}, ErrValidation
		}
	}
	fields["id"] = json.RawMessage(`""`)
	fields["builtIn"] = json.RawMessage(`false`)
	raw, err := json.Marshal(fields)
	if err != nil {
		return snapshotTheme{}, err
	}
	t := readFrozenTheme(raw)
	if t == nil || !themeHighlight.MatchString(t.Accent) || strings.ContainsRune(t.Name, 0) || strings.ContainsRune(t.Word, 0) {
		return snapshotTheme{}, ErrValidation
	}
	t.Name = documentTrim(t.Name)
	if snapshotSchemaLength(t.Name) > 60 {
		return snapshotTheme{}, ErrValidation
	}
	if t.Name == "" {
		t.Name = "My theme"
	}
	t.Accent = strings.ToLower(t.Accent)
	return *t, nil
}

func importTheme(raw json.RawMessage) (snapshotTheme, error) {
	var file string
	var envelope domain.JSONObject
	var format string
	var version int
	if json.Unmarshal(raw, &file) != nil || len(file) > 16384 ||
		json.Unmarshal([]byte(file), &envelope) != nil || len(envelope) != 3 ||
		json.Unmarshal(envelope["format"], &format) != nil || format != "dossier-theme" ||
		json.Unmarshal(envelope["version"], &version) != nil || version < 1 || version > 4 {
		return snapshotTheme{}, ErrValidation
	}
	return themeLook(envelope["theme"], true)
}

func (s *Store) ChangeTheme(ctx context.Context, token, profile, key string, body domain.JSONObject, now time.Time) (bool, error) {
	var action, id, revision string
	if json.Unmarshal(body["action"], &action) != nil || json.Unmarshal(body["revision"], &revision) != nil || len(revision) != 64 {
		return false, ErrValidation
	}
	want := 2
	var theme snapshotTheme
	var err error
	switch action {
	case "UPDATE", "CREATE":
		want++
		theme, err = themeLook(body["theme"], false)
	case "IMPORT":
		want++
		theme, err = importTheme(body["file"])
	case "DELETE", "DUPLICATE":
	default:
		return false, ErrValidation
	}
	if err != nil {
		return false, err
	}
	if action == "UPDATE" || action == "DELETE" {
		want++
		if string(body["confirmShared"]) != "true" {
			return false, ErrValidation
		}
	}
	if action == "UPDATE" || action == "DELETE" || action == "DUPLICATE" {
		want++
		if json.Unmarshal(body["id"], &id) != nil || !pdfResourceID.MatchString(id) {
			return false, ErrValidation
		}
	}
	if len(body) != want {
		return false, ErrValidation
	}
	return s.applicationWrite(ctx, token, profile, "", key, "themeLibrary", body, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		data, prefs, err := s.themeLibraryTx(ctx, tx, profile)
		if err != nil {
			return err
		}
		if data.Revision != revision {
			return ErrConflict
		}
		if err := s.checkResumeEdit(ctx, tx, profile); err != nil {
			return err
		}
		saved := theme
		if id != "" {
			i := slices.IndexFunc(data.Themes, func(t snapshotTheme) bool { return t.ID == id })
			if i < 0 || (data.Themes[i].BuiltIn && action != "DUPLICATE") {
				return ErrConflict
			}
			if action == "DUPLICATE" {
				saved = data.Themes[i]
				saved.BuiltIn = false
				name := []rune(saved.Name + " copy")
				saved.Name = string(name[:min(len(name), 60)])
			}
		}
		switch action {
		case "DELETE":
			// Existing foreign keys clear live document links. Sent snapshots
			// retain their own look; other profiles resolve a missing ID as Editorial.
			if err := oneRow(tx.ExecContext(ctx, s.rebind(`DELETE FROM "Theme" WHERE id=? AND "builtIn"=false`), id)); err != nil {
				return err
			}
			if data.BaseID != id {
				return nil
			}
			saved.ID = "editorial"
		case "UPDATE":
			saved.ID = id
			// Use the same ordered field list as the snapshot and insert paths.
			columns := strings.Split(snapshotThemeColumns, ", ")
			values := themeValues(saved)
			var set []string
			var args []any
			for i, col := range columns {
				if col == `"id"` || col == `"builtIn"` {
					continue
				}
				set = append(set, col+"=?")
				args = append(args, values[i])
			}
			args = append(args, timestampArg(s.dialect, now), id)
			if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Theme" SET `+strings.Join(set, ",")+`,"updatedAt"=? WHERE id=? AND "builtIn"=false`), args...)); err != nil {
				return err
			}
		default:
			saved.ID, err = randomid.New("theme_")
			if err != nil {
				return err
			}
			if err := s.insertTheme(ctx, tx, saved, now); err != nil {
				return err
			}
		}
		prefs.settings["baseThemeId"], _ = json.Marshal(saved.ID)
		return s.savePreferences(ctx, tx, profile, prefs, now)
	})
}
