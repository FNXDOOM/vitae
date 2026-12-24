package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// DocumentLayout mirrors the presentation choices in loadDocuments. It
// deliberately excludes the profile, photo, document text and raw settings.
type DocumentLayout struct {
	Theme             snapshotTheme         `json:"theme"`
	Paper             string                `json:"paper"`
	DateFormat        string                `json:"dateFormat"`
	Sections          snapshotSectionLayout `json:"sections"`
	OwnSections       bool                  `json:"ownSections"`
	OwnCopy           *string               `json:"ownCopy"`
	IncludeReferences bool                  `json:"includeReferences"`
	EntrySkills       bool                  `json:"entrySkills"`
}

// GetDocumentLayout resolves one visible, persisted resume or cover letter.
// It is internal to the backend; mobile v1 document responses stay unchanged.
func (s *Store) GetDocumentLayout(ctx context.Context, applicationID, profileID string, kind domain.DocumentKind) (DocumentLayout, error) {
	var source documentLayoutSource
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		return s.documentLayoutTx(ctx, tx, applicationID, profileID, kind, &source)
	})
	if err != nil {
		return DocumentLayout{}, err
	}
	return source.layout, nil
}

// Keep the profile inputs from the layout read for the renderer. Layout-only
// callers do not load document text, live profile entries or photo data.
type documentLayoutSource struct {
	layout   DocumentLayout
	frozen   jsonColumn
	own      snapshotProfileSettings
	headline string
	summary  string
}

func (s *Store) documentLayoutTx(ctx context.Context, tx *sql.Tx, applicationID, profileID string, kind domain.DocumentKind, source *documentLayoutSource) error {
	if applicationID == "" || profileID == "" || (kind != domain.DocumentKindResume && kind != domain.DocumentKindCoverLetter) {
		return fmt.Errorf("%w: application, profile and printable document required", ErrValidation)
	}
	var sections, extracted jsonColumn
	var themeID sql.NullString
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT a."sections", a."frozen", a."extracted", d."themeId"
			FROM "Application" a JOIN "Document" d ON d."applicationId" = a."id"
			WHERE a."id" = ? AND a."profileId" = ? AND d."kind" = ?
			AND a."archivedAt" IS NULL AND a."awaitingReview" = false`), applicationID, profileID, kind).
		Scan(&sections, &source.frozen, &extracted, &themeID)
	if err != nil {
		return notFoundOrWrap("document layout", err)
	}
	source.own, source.headline, source.summary, err = s.loadSnapshotProfileSettingsTx(ctx, tx, profileID)
	if err != nil {
		return err
	}
	source.layout = DocumentLayout{}
	layout := &source.layout
	layout.Sections, layout.OwnSections = validSnapshotSectionLayoutJSON(sections.Raw)
	if !layout.OwnSections {
		layout.Sections = source.own.ResumeSections
	}
	sentTheme, sent := layout.applyFrozen(source.frozen.Raw, kind)
	if !sent {
		settings, err := s.loadSnapshotSettingsTx(ctx, tx)
		if err != nil {
			return err
		}
		layout.Paper = settingEnum(settings, "paper", []string{"A4", "LETTER"}, "A4")
		layout.DateFormat = settingEnum(settings, "dateFormat", []string{"DAY_MONTH_YEAR", "MONTH_DAY_YEAR", "NUMERIC"}, "DAY_MONTH_YEAR")
		layout.IncludeReferences = settingFlag(settings, "includeRefs", false) && extractedAsksForReferences(extracted)
		layout.EntrySkills = settingFlag(settings, "entrySkills", true)
	}
	if layout.Sections.WithReferences != nil && *layout.Sections.WithReferences {
		layout.IncludeReferences = true
	}
	if sentTheme != nil {
		layout.Theme = *sentTheme
		return nil
	}
	if themeID.Valid {
		theme, found, err := s.findSnapshotThemeTx(ctx, tx, themeID.String)
		if err != nil {
			return err
		}
		if found {
			layout.Theme = theme
			return nil
		}
	}
	layout.Theme, err = s.snapshotBaseThemeTx(ctx, tx, &source.own)
	return err
}

// A hand-edited draft owns its profile but still follows live layout settings.
// An unreadable theme falls back independently of the other sent settings.
func (layout *DocumentLayout) applyFrozen(raw []byte, kind domain.DocumentKind) (*snapshotTheme, bool) {
	copy, ok := validSnapshotCopyJSON(raw)
	if !ok {
		return nil, false
	}
	source := "edited"
	layout.OwnCopy = &source
	if copy.object["themes"] == nil || copy.object["paper"] == nil || copy.object["dateFormat"] == nil {
		return nil, false
	}
	source = "sent"
	var themes map[string]json.RawMessage
	layout.EntrySkills = true
	for key, target := range map[string]any{
		"themes": &themes, "paper": &layout.Paper, "dateFormat": &layout.DateFormat,
		"includeReferences": &layout.IncludeReferences, "entrySkills": &layout.EntrySkills,
	} {
		if value := copy.object[key]; value != nil {
			// Types and enum values were validated by validSnapshotCopyJSON.
			if err := json.Unmarshal(value, target); err != nil {
				return nil, false
			}
		}
	}
	return readFrozenTheme(themes[string(kind)]), true
}

var themeHighlight = regexp.MustCompile(`^#[a-fA-F0-9]{6}$`)

// Match frozenTheme and themeLooksSchema, including defaults for old exports.
func readFrozenTheme(raw []byte) *snapshotTheme {
	value, ok := decodeSnapshotSchemaJSON(raw)
	fields, object := snapshotSchemaObject(value)
	if !ok || !object {
		return nil
	}
	font := snapshotSchemaEnum("NEWSREADER", "GARAMOND", "SOURCE_SERIF", "LORA", "LIBRE_CASLON", "PLAYFAIR",
		"FRAUNCES", "GEIST", "PLEX_SANS", "INTER", "MANROPE", "WORK_SANS", "SPACE_GROTESK", "JOST",
		"ARCHIVO_WIDE", "PLEX_MONO", "JETBRAINS_MONO")
	text := func(v any) bool { _, ok := v.(string); return ok }
	required := map[string]func(any) bool{
		"id": text, "name": text, "builtIn": snapshotSchemaBoolean, "headFont": font, "bodyFont": font, "accent": text,
		"layout":       snapshotSchemaEnum("SINGLE", "SIDE_HEADINGS", "SPLIT", "SPLIT_END", "COLUMNS"),
		"align":        snapshotSchemaEnum("LEFT", "CENTER"),
		"headingStyle": snapshotSchemaEnum("RULE", "CAPS", "PLAIN", "BAR", "BAND", "WIDE", "BOLD_RULE"),
		"density":      snapshotSchemaEnum("COMPACT", "REGULAR", "AIRY"),
	}
	optional := map[string]func(any) bool{
		"headerStyle":   snapshotSchemaEnum("PLAIN", "BANNER"),
		"sidebarStyle":  snapshotSchemaEnum("PLAIN", "TINTED", "DARK"),
		"dateStyle":     snapshotSchemaEnum("INLINE", "TIMELINE"),
		"photoShape":    snapshotSchemaEnum("CIRCLE", "ROUNDED", "SQUARE", "PORTRAIT", "ROUNDED_PORTRAIT", "ARCH", "DISC"),
		"photoPosition": snapshotSchemaEnum("HEADER_END", "HEADER_START", "ABOVE_NAME", "SIDEBAR"),
		"photoSize":     snapshotSchemaEnum("REGULAR", "LARGE"),
		"pageStyle":     snapshotSchemaEnum("WHITE", "TINT", "FADE_DOWN", "FADE_ACROSS"),
		"nameStyle":     snapshotSchemaEnum("REGULAR", "LARGE", "LARGE_CAPS"),
		"languageStyle": snapshotSchemaEnum("WORDS", "DOTS", "LINE", "TABLE"),
		"highlight":     text, "word": text, "edgeBar": snapshotSchemaBoolean, "verticalWord": snapshotSchemaBoolean,
		"glow": snapshotSchemaBoolean, "quoteMark": snapshotSchemaBoolean, "scriptHeadline": snapshotSchemaBoolean,
		"keepsLayout": snapshotSchemaBoolean,
	}
	for key, valid := range required {
		if !valid(fields[key]) {
			return nil
		}
	}
	for key, v := range fields {
		if valid := optional[key]; valid != nil {
			if !valid(v) {
				return nil
			}
		} else if required[key] == nil {
			delete(fields, key) // Avoid case-insensitive JSON aliases overriding exact keys.
		}
	}
	data, err := json.Marshal(fields)
	theme := editorialSnapshotTheme()
	if err != nil || json.Unmarshal(data, &theme) != nil || (theme.Highlight != "" && !themeHighlight.MatchString(theme.Highlight)) {
		return nil
	}
	theme.Highlight = strings.ToLower(theme.Highlight)
	theme.Word = strings.Join(strings.FieldsFunc(theme.Word, func(r rune) bool {
		return r == '\ufeff' || (unicode.IsSpace(r) && r != '\u0085')
	}), " ")
	if snapshotSchemaLength(theme.Word) > 24 {
		return nil
	}
	return &theme
}
