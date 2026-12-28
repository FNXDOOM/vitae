package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// DocumentRenderContext contains private renderer inputs, never a mobile DTO.
type DocumentRenderContext struct {
	Layout            DocumentLayout `json:"layout"`
	today             time.Time
	profileOrders     snapshotProfileSettings
	PrintCSS          string                `json:"printCss"`
	Profile           snapshotProfile       `json:"profile"`
	Units             []domain.DocumentUnit `json:"units"`
	Trimmed           []domain.TrimmedEntry `json:"trimmed"`
	Language          string                `json:"language"`
	Photo             *string               `json:"photo"`
	FollowThemeLayout *bool                 `json:"followThemeLayout"`
	ResumeColumns     *[][]ResumeSection    `json:"resumeColumns,omitempty"`
	Letter            *LetterFrame          `json:"letter"`
}

type LetterFrame struct {
	Company  string       `json:"company"`
	Location string       `json:"location"`
	Tone     string       `json:"tone"`
	Date     string       `json:"date"`
	Parts    []LetterPart `json:"parts"`
}

// GetDocumentRenderContext reads the layout and its content in one snapshot.
// now must use the web server's timezone, including for historical send dates.
func (s *Store) GetDocumentRenderContext(ctx context.Context, applicationID, profileID string, kind domain.DocumentKind, now time.Time) (DocumentRenderContext, error) {
	var result DocumentRenderContext
	if now.IsZero() {
		return result, fmt.Errorf("%w: server time required", ErrValidation)
	}
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		return s.documentRenderTx(ctx, tx, applicationID, profileID, kind, now, PDFStyle{}, &result)
	})
	if err != nil {
		return DocumentRenderContext{}, err
	}
	result.arrange()
	return result, nil
}

func (s *Store) documentRenderTx(ctx context.Context, tx *sql.Tx, applicationID, profileID string, kind domain.DocumentKind, now time.Time, style PDFStyle, result *DocumentRenderContext) error {
	*result = DocumentRenderContext{}
	var source documentLayoutSource
	if err := s.documentLayoutTx(ctx, tx, applicationID, profileID, kind, &source); err != nil {
		return err
	}
	result.Layout = source.layout
	result.today = now
	result.profileOrders = source.own
	// A temporary theme supplies its own font and layout defaults, even on
	// a frozen copy. An explicit application layout preference still wins.
	if style.ThemeID != "" {
		theme, found, err := s.findSnapshotThemeTx(ctx, tx, style.ThemeID)
		if err != nil {
			return err
		}
		if !found {
			return ErrNotFound
		}
		result.Layout.Theme = theme
	}
	if style.HeadFont != "" {
		result.Layout.Theme.HeadFont = style.HeadFont
	}
	if style.BodyFont != "" {
		result.Layout.Theme.BodyFont = style.BodyFont
	}
	var units, trimmed jsonColumn
	var sentAt nullTimestamp
	var photo, follow sql.NullBool
	var frame LetterFrame
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT a."sentAt", a."showPhoto", a."followThemeLayout",
			a."company", a."location", a."tone", a."language", d."units", d."trimmed"
			FROM "Application" a JOIN "Document" d ON d."applicationId" = a."id"
			WHERE a."id" = ? AND a."profileId" = ? AND d."kind" = ?
			AND a."archivedAt" IS NULL AND a."awaitingReview" = false`), applicationID, profileID, kind).
		Scan(&sentAt, &photo, &follow, &frame.Company, &frame.Location, &frame.Tone, &result.Language, &units, &trimmed)
	if err != nil {
		return notFoundOrWrap("document rendering inputs", err)
	}
	result.Units = domain.ParseDocumentUnits(units.Raw)
	if result.Units == nil {
		return ErrNotFound
	}
	result.Trimmed = domain.ParseTrimmedEntries(trimmed.Raw)
	if result.Layout.OwnCopy != nil {
		profile, _, _, ok := readExistingSnapshot(source.frozen)
		if !ok {
			return fmt.Errorf("cannot decode saved document profile")
		}
		result.Profile = profile
	} else {
		result.Profile, err = s.loadSnapshotProfileTx(ctx, tx, profileID, source.headline, source.summary, source.own)
		if err != nil {
			return err
		}
	}
	if kind == domain.DocumentKindCoverLetter {
		frame.Date = letterDay(now, sentAt)
		result.Letter = &frame
		return nil
	}
	if !follow.Valid {
		follow.Bool = result.Layout.Theme.KeepsLayout
	}
	result.FollowThemeLayout = &follow.Bool
	if photo.Valid && !photo.Bool {
		return nil
	}
	return s.resumePhotoTx(ctx, tx, result, photo.Valid && photo.Bool)
}

func (s *Store) resumePhotoTx(ctx context.Context, tx *sql.Tx, result *DocumentRenderContext, force bool) error {
	// Photos always come from live profile fields, even on a sent copy.
	var src string
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT "value" FROM "ProfileField"
			WHERE "key" = 'photo' AND length("value") <= 700000
			AND (? OR NOT EXISTS (SELECT 1 FROM "ProfileField"
				WHERE "key" = 'photoOnResumes' AND "value" = 'false'))`), force).Scan(&src)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read resume photo: %w", err)
	}
	if validResumePhoto(src) {
		result.Photo = &src
	}
	return nil
}

func (result *DocumentRenderContext) arrange() {
	result.PrintCSS = result.Layout.printCSS()
	if result.Letter == nil {
		columns := result.resumeColumns()
		result.ResumeColumns = &columns
	} else {
		result.Letter.Parts = result.letterParts()
	}
}

func letterDay(now time.Time, sentAt nullTimestamp) string {
	if sentAt.Valid {
		return sentAt.Time.In(now.Location()).Format(time.DateOnly)
	}
	return now.Format(time.DateOnly)
}

var photoURL = regexp.MustCompile(`^data:image/(jpeg|png|webp);base64,([A-Za-z0-9+/]+={0,2})$`)

// Match photo.ts: validate the bounded data URL and inspect the signature
// using only the first 24 base64 characters. Never fetch an external image.
func validResumePhoto(src string) bool {
	if len(src) > 700000 {
		return false
	}
	match := photoURL.FindStringSubmatch(src)
	if match == nil {
		return false
	}
	prefix := match[2][:min(24, len(match[2]))]
	encoding := base64.RawStdEncoding
	if strings.HasSuffix(prefix, "=") {
		encoding = base64.StdEncoding
	}
	data, err := encoding.DecodeString(prefix)
	if err != nil {
		return false
	}
	switch match[1] {
	case "jpeg":
		return strings.HasPrefix(string(data), "\xff\xd8\xff")
	case "png":
		return strings.HasPrefix(string(data), "\x89PNG")
	case "webp":
		return len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP"
	}
	return false
}
