package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"
)

type jsonColumn struct {
	Raw   []byte
	Valid bool
}

func (value *jsonColumn) Scan(source any) error {
	value.Raw = nil
	value.Valid = false
	switch typed := source.(type) {
	case nil:
		return nil
	case []byte:
		value.Raw = append([]byte(nil), typed...)
	case string:
		value.Raw = []byte(typed)
	case json.RawMessage:
		value.Raw = append([]byte(nil), typed...)
	default:
		return fmt.Errorf("unsupported JSON value of type %T", source)
	}
	value.Valid = true
	return nil
}

type flexibleBool struct {
	Value bool
}

func (value *flexibleBool) Scan(source any) error {
	switch typed := source.(type) {
	case bool:
		value.Value = typed
	case int64:
		value.Value = typed != 0
	case string:
		parsed, err := strconv.ParseBool(typed)
		if err != nil {
			return err
		}
		value.Value = parsed
	case []byte:
		parsed, err := strconv.ParseBool(string(typed))
		if err != nil {
			return err
		}
		value.Value = parsed
	default:
		return fmt.Errorf("unsupported boolean value of type %T", source)
	}
	return nil
}

func snapshotNumber(value sql.NullInt64) *float64 {
	if !value.Valid {
		return nil
	}
	converted := float64(value.Int64)
	return &converted
}

func (s *Store) jsonPlaceholder() string {
	if s.dialect == DialectPostgres {
		return "CAST(? AS JSONB)"
	}
	return "?"
}

func querySnapshotRows[T any](
	ctx context.Context,
	s *Store,
	transaction *sql.Tx,
	query string,
	args []any,
	scan func(rowScanner) (T, error),
) (items []T, err error) {
	rows, err := transaction.QueryContext(ctx, s.rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close snapshot rows: %w", closeErr))
		}
	}()
	items = make([]T, 0)
	for rows.Next() {
		item, scanErr := scan(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, rowsErr
	}
	return items, nil
}

// frozenDataForSendTx assembles the same copy as frozenDataForSend in the web
// app. The caller holds the application row lock and writes both returned JSON
// values in its status transaction.
func (s *Store) frozenDataForSendTx(
	ctx context.Context,
	transaction *sql.Tx,
	applicationID string,
	now time.Time,
) ([]byte, []byte, error) {
	var profileID sql.NullString
	var sections jsonColumn
	var extracted jsonColumn
	var frozen jsonColumn
	err := transaction.QueryRowContext(
		ctx,
		s.rebind("SELECT \"profileId\", \"sections\", \"extracted\", \"frozen\" FROM \"Application\" WHERE \"id\" = ?"),
		applicationID,
	).Scan(&profileID, &sections, &extracted, &frozen)
	if err != nil {
		return nil, nil, notFoundOrWrap("application snapshot", err)
	}
	resolvedProfileID := ""
	if profileID.Valid {
		resolvedProfileID = profileID.String
	} else {
		resolvedProfileID, err = s.firstProfileID(ctx, transaction, now)
		if err != nil {
			return nil, nil, err
		}
	}
	own, headline, summary, err := s.loadSnapshotProfileSettingsTx(ctx, transaction, resolvedProfileID)
	if err != nil {
		return nil, nil, err
	}
	baseTheme, err := s.snapshotBaseThemeTx(ctx, transaction, &own)
	if err != nil {
		return nil, nil, err
	}
	liveProfile, err := s.loadSnapshotProfileTx(ctx, transaction, resolvedProfileID, headline, summary, own)
	if err != nil {
		return nil, nil, err
	}
	settings, err := s.loadSnapshotSettingsTx(ctx, transaction)
	if err != nil {
		return nil, nil, err
	}
	resumeTheme, letterTheme, err := s.snapshotDocumentThemesTx(ctx, transaction, applicationID, baseTheme)
	if err != nil {
		return nil, nil, err
	}

	profile := liveProfile
	edited := []string{}
	added := []string{}
	if existing, existingEdited, existingAdded, ok := readExistingSnapshot(frozen); ok {
		profile = existing
		edited = existingEdited
		added = existingAdded
	}
	copy := snapshotCopy{
		Profile: profile,
		Edited:  edited,
		Added:   added,
		Themes: snapshotThemes{
			Resume:      resumeTheme,
			CoverLetter: letterTheme,
		},
		Paper:             settingEnum(settings, "paper", []string{"A4", "LETTER"}, "A4"),
		DateFormat:        settingEnum(settings, "dateFormat", []string{"DAY_MONTH_YEAR", "MONTH_DAY_YEAR", "NUMERIC"}, "DAY_MONTH_YEAR"),
		IncludeReferences: settingFlag(settings, "includeRefs", false) && extractedAsksForReferences(extracted),
		EntrySkills:       settingFlag(settings, "entrySkills", true),
		FollowedBase:      !sections.Valid,
	}
	frozenJSON, err := json.Marshal(copy)
	if err != nil {
		return nil, nil, fmt.Errorf("encode frozen application copy: %w", err)
	}
	sectionsJSON := sections.Raw
	if !sections.Valid {
		sectionsJSON, err = json.Marshal(own.ResumeSections)
		if err != nil {
			return nil, nil, fmt.Errorf("encode base section layout: %w", err)
		}
	}
	return frozenJSON, sectionsJSON, nil
}

func (s *Store) loadSnapshotProfileSettingsTx(
	ctx context.Context,
	transaction *sql.Tx,
	profileID string,
) (snapshotProfileSettings, string, string, error) {
	var headline string
	var summary string
	var stored jsonColumn
	err := transaction.QueryRowContext(
		ctx,
		s.rebind("SELECT \"headline\", \"summary\", \"settings\" FROM \"Profile\" WHERE \"id\" = ?"),
		profileID,
	).Scan(&headline, &summary, &stored)
	if err != nil {
		return snapshotProfileSettings{}, "", "", notFoundOrWrap("profile settings", err)
	}
	return parseSnapshotProfileSettings(stored), headline, summary, nil
}

func (s *Store) loadSnapshotSettingsTx(ctx context.Context, transaction *sql.Tx) (map[string]string, error) {
	type settingRow struct {
		Key   string
		Value string
	}
	rows, err := querySnapshotRows(ctx, s, transaction, `SELECT "key", "value" FROM "Setting"
		WHERE "key" IN ('paper', 'dateFormat', 'includeRefs', 'entrySkills')`, nil, func(row rowScanner) (settingRow, error) {
		var setting settingRow
		err := row.Scan(&setting.Key, &setting.Value)
		return setting, err
	})
	if err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}
	values := make(map[string]string, len(rows))
	for _, row := range rows {
		values[row.Key] = row.Value
	}
	return values, nil
}

const snapshotThemeColumns = "\"id\", \"name\", \"builtIn\", \"headFont\", \"bodyFont\", \"accent\", " +
	"\"layout\", \"align\", \"headingStyle\", \"density\", \"headerStyle\", \"sidebarStyle\", " +
	"\"dateStyle\", \"photoShape\", \"photoPosition\", \"photoSize\", \"highlight\", \"pageStyle\", " +
	"\"nameStyle\", \"languageStyle\", \"edgeBar\", \"verticalWord\", \"word\", \"glow\", \"quoteMark\", " +
	"\"scriptHeadline\", \"keepsLayout\""

func (s *Store) findSnapshotThemeTx(
	ctx context.Context,
	transaction *sql.Tx,
	id string,
) (snapshotTheme, bool, error) {
	return scanSnapshotTheme(transaction.QueryRowContext(ctx,
		s.rebind("SELECT "+snapshotThemeColumns+" FROM \"Theme\" WHERE \"id\" = ?"), id))
}

func scanSnapshotTheme(row rowScanner) (snapshotTheme, bool, error) {
	var theme snapshotTheme
	var builtIn flexibleBool
	var edgeBar flexibleBool
	var verticalWord flexibleBool
	var glow flexibleBool
	var quoteMark flexibleBool
	var scriptHeadline flexibleBool
	var keepsLayout flexibleBool
	err := row.Scan(
		&theme.ID,
		&theme.Name,
		&builtIn,
		&theme.HeadFont,
		&theme.BodyFont,
		&theme.Accent,
		&theme.Layout,
		&theme.Align,
		&theme.HeadingStyle,
		&theme.Density,
		&theme.HeaderStyle,
		&theme.SidebarStyle,
		&theme.DateStyle,
		&theme.PhotoShape,
		&theme.PhotoPosition,
		&theme.PhotoSize,
		&theme.Highlight,
		&theme.PageStyle,
		&theme.NameStyle,
		&theme.LanguageStyle,
		&edgeBar,
		&verticalWord,
		&theme.Word,
		&glow,
		&quoteMark,
		&scriptHeadline,
		&keepsLayout,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return snapshotTheme{}, false, nil
	}
	if err != nil {
		return snapshotTheme{}, false, fmt.Errorf("load theme: %w", err)
	}
	theme.BuiltIn = builtIn.Value
	theme.EdgeBar = edgeBar.Value
	theme.VerticalWord = verticalWord.Value
	theme.Glow = glow.Value
	theme.QuoteMark = quoteMark.Value
	theme.ScriptHeadline = scriptHeadline.Value
	theme.KeepsLayout = keepsLayout.Value
	return theme, true, nil
}

func (s *Store) snapshotBaseThemeTx(
	ctx context.Context,
	transaction *sql.Tx,
	settings *snapshotProfileSettings,
) (snapshotTheme, error) {
	theme, found, err := s.findSnapshotThemeTx(ctx, transaction, settings.BaseThemeID)
	if err != nil {
		return snapshotTheme{}, err
	}
	if found {
		return theme, nil
	}
	if settings.BaseThemeID != "editorial" {
		settings.BaseThemeID = "editorial"
		theme, found, err = s.findSnapshotThemeTx(ctx, transaction, "editorial")
		if err != nil {
			return snapshotTheme{}, err
		}
		if found {
			return theme, nil
		}
	}
	return editorialSnapshotTheme(), nil
}

func (s *Store) snapshotDocumentThemesTx(
	ctx context.Context,
	transaction *sql.Tx,
	applicationID string,
	baseTheme snapshotTheme,
) (*snapshotTheme, *snapshotTheme, error) {
	type documentRow struct {
		Kind    string
		ThemeID sql.NullString
	}
	documents, err := querySnapshotRows(
		ctx,
		s,
		transaction,
		"SELECT \"kind\", \"themeId\" FROM \"Document\" WHERE \"applicationId\" = ?",
		[]any{applicationID},
		func(row rowScanner) (documentRow, error) {
			var document documentRow
			err := row.Scan(&document.Kind, &document.ThemeID)
			return document, err
		},
	)
	if err != nil {
		return nil, nil, fmt.Errorf("load document themes: %w", err)
	}
	themes := map[string]snapshotTheme{
		"RESUME":       baseTheme,
		"COVER_LETTER": baseTheme,
	}
	seen := map[string]bool{}
	for _, document := range documents {
		if (document.Kind != "RESUME" && document.Kind != "COVER_LETTER") || seen[document.Kind] {
			continue
		}
		seen[document.Kind] = true
		if !document.ThemeID.Valid {
			continue
		}
		theme, found, err := s.findSnapshotThemeTx(ctx, transaction, document.ThemeID.String)
		if err != nil {
			return nil, nil, err
		}
		if found {
			themes[document.Kind] = theme
		}
	}
	resumeTheme := themes["RESUME"]
	letterTheme := themes["COVER_LETTER"]
	return &resumeTheme, &letterTheme, nil
}
