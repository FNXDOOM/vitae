package store

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Picker order and style overrides are checked against src/lib/themes.ts.
//
//go:embed themes.json
var themeDefinitions []byte

func builtInThemes() ([]snapshotTheme, error) {
	var overrides []json.RawMessage
	if err := json.Unmarshal(themeDefinitions, &overrides); err != nil {
		return nil, err
	}
	themes := make([]snapshotTheme, len(overrides))
	for i, data := range overrides {
		// Editorial uses the original default values for all optional styles.
		themes[i] = editorialSnapshotTheme()
		if err := json.Unmarshal(data, &themes[i]); err != nil {
			return nil, err
		}
	}
	return themes, nil
}

// Only called in the fresh-install transaction. Startup never overwrites
// themes or changes their timestamps in an existing installation.
func (s *Store) seedThemes(ctx context.Context, tx *sql.Tx, now time.Time) error {
	themes, err := builtInThemes()
	if err != nil {
		return err
	}
	for _, t := range themes {
		if err := s.insertTheme(ctx, tx, t, now); err != nil {
			return fmt.Errorf("initialize theme %s: %w", t.ID, err)
		}
	}
	return nil
}

func themeValues(t snapshotTheme) []any {
	return []any{t.ID, t.Name, t.BuiltIn, t.HeadFont, t.BodyFont, t.Accent, t.Layout, t.Align, t.HeadingStyle, t.Density,
		t.HeaderStyle, t.SidebarStyle, t.DateStyle, t.PhotoShape, t.PhotoPosition, t.PhotoSize, t.Highlight, t.PageStyle, t.NameStyle, t.LanguageStyle,
		t.EdgeBar, t.VerticalWord, t.Word, t.Glow, t.QuoteMark, t.ScriptHeadline, t.KeepsLayout}
}

func (s *Store) insertTheme(ctx context.Context, tx *sql.Tx, theme snapshotTheme, now time.Time) error {
	stamp := timestampArg(s.dialect, now)
	values := append(themeValues(theme), stamp, stamp)
	query := `INSERT INTO "Theme" (` + snapshotThemeColumns + `,"createdAt","updatedAt") VALUES (` + strings.Repeat("?,", len(values)-1) + `?)`
	return oneRow(tx.ExecContext(ctx, s.rebind(query), values...))
}

var pdfResourceID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,100}$`)

func pdfFonts() []domain.PDFChoice {
	return []domain.PDFChoice{
		{ID: "NEWSREADER", Name: "Newsreader"}, {ID: "GARAMOND", Name: "Garamond"}, {ID: "SOURCE_SERIF", Name: "Source Serif"},
		{ID: "LORA", Name: "Lora"}, {ID: "LIBRE_CASLON", Name: "Caslon"}, {ID: "PLAYFAIR", Name: "Playfair"},
		{ID: "FRAUNCES", Name: "Fraunces"}, {ID: "GEIST", Name: "Geist"}, {ID: "PLEX_SANS", Name: "Plex Sans"},
		{ID: "INTER", Name: "Inter"}, {ID: "MANROPE", Name: "Manrope"}, {ID: "WORK_SANS", Name: "Work Sans"},
		{ID: "SPACE_GROTESK", Name: "Space Grotesk"}, {ID: "JOST", Name: "Jost"}, {ID: "ARCHIVO_WIDE", Name: "Archivo Wide"},
		{ID: "PLEX_MONO", Name: "Plex Mono"}, {ID: "JETBRAINS_MONO", Name: "JetBrains Mono"},
	}
}

func validPDFFont(value any) bool {
	for _, font := range pdfFonts() {
		if value == font.ID {
			return true
		}
	}
	return false
}

func (s *Store) PDFStyles(ctx context.Context, token, profile, app string, now time.Time) (domain.PDFStyles, error) {
	catalog := domain.PDFStyles{Themes: []domain.PDFChoice{}, Fonts: pdfFonts()}
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, token, now, false); err != nil {
			return err
		}
		var found int
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT 1 FROM "Application" WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`), app, profile).Scan(&found); err != nil {
			return notFoundOrWrap("application", err)
		}
		var err error
		catalog.Themes, err = resumeThemes(ctx, tx)
		return err
	})
	if err != nil {
		return domain.PDFStyles{}, err
	}
	return catalog, nil
}

func resumeThemes(ctx context.Context, tx *sql.Tx) ([]domain.PDFChoice, error) {
	builtins, err := builtInThemes()
	if err != nil {
		return nil, err
	}
	ranks := make(map[string]int, len(builtins))
	for i, t := range builtins {
		ranks[t.ID] = i + 1
	}
	themes := []domain.PDFChoice{}
	rows, err := tx.QueryContext(ctx, `SELECT id,name FROM "Theme" ORDER BY "createdAt" ASC,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var item domain.PDFChoice
		if err := rows.Scan(&item.ID, &item.Name); err != nil {
			return nil, err
		}
		if pdfResourceID.MatchString(item.ID) && documentTrim(item.Name) != "" {
			themes = append(themes, item)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Unranked custom themes follow all built-ins, oldest first.
	sort.SliceStable(themes, func(i, j int) bool {
		a, b := ranks[themes[i].ID], ranks[themes[j].ID]
		return a != 0 && (b == 0 || a < b)
	})
	return themes, nil
}
