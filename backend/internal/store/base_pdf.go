package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"regexp"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Chromium emits plain page dictionaries. Stop counting at two: the only
// decision here is whether another fit step is necessary.
var chromiumPage = regexp.MustCompile(`/Type\s*/Page\b`)

type basePDFSource struct {
	document DocumentRenderContext
	name     pdfName
}

func (s *Store) basePDFSource(ctx context.Context, token, profile string, day time.Time, now func() time.Time) (basePDFSource, error) {
	var out basePDFSource
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		out = basePDFSource{}
		if err := s.requireActiveToken(ctx, tx, token, now(), false); err != nil {
			return err
		}
		own, headline, summary, err := s.loadSnapshotProfileSettingsTx(ctx, tx, profile)
		if err != nil {
			return err
		}
		settings, err := s.loadSnapshotSettingsTx(ctx, tx)
		if err != nil {
			return err
		}
		theme, err := s.snapshotBaseThemeTx(ctx, tx, &own)
		if err != nil {
			return err
		}
		doc := &out.document
		doc.profileOrders, doc.today, doc.Language = own, day, own.ResumeLanguage
		doc.Layout = DocumentLayout{
			Theme: theme, Sections: own.ResumeSections,
			Paper:             settingEnum(settings, "paper", []string{"A4", "LETTER"}, "A4"),
			DateFormat:        settingEnum(settings, "dateFormat", []string{"DAY_MONTH_YEAR", "MONTH_DAY_YEAR", "NUMERIC"}, "DAY_MONTH_YEAR"),
			EntrySkills:       settingFlag(settings, "entrySkills", true),
			IncludeReferences: settingFlag(settings, "includeRefs", false),
		}
		doc.Profile, err = s.loadSnapshotProfileTx(ctx, tx, profile, headline, summary, own)
		if err != nil {
			return err
		}
		if err := s.resumePhotoTx(ctx, tx, doc, false); err != nil {
			return err
		}
		out.name.name = doc.Profile.Basics.Name
		return tx.QueryRowContext(ctx, s.rebind(`SELECT COALESCE((SELECT value FROM "Setting" WHERE "key"='fileNamePattern'),?)`), defaultPDFPattern).Scan(&out.name.pattern)
	})
	return out, err
}

// RenderBasePDF has no stored Document revision. Compare the complete source
// again before releasing any bytes, including shared fields, theme and photo.
func (s *Store) RenderBasePDF(ctx context.Context, token, profile string, now func() time.Time, render func(context.Context, []byte) ([]byte, error)) (PDFDownload, error) {
	if !pdfResourceID.MatchString(profile) || token == "" || now == nil || render == nil {
		return PDFDownload{}, ErrValidation
	}
	day := now()
	if day.IsZero() {
		return PDFDownload{}, ErrValidation
	}
	source, err := s.basePDFSource(ctx, token, profile, day, now)
	if err != nil {
		return PDFDownload{}, err
	}
	var body []byte
	for fit := 0; fit <= 4; fit++ {
		if err := ctx.Err(); err != nil {
			return PDFDownload{}, err
		}
		doc := source.document
		html, err := doc.PrintBaseHTML(fit)
		if err != nil {
			return PDFDownload{}, ErrPDFRender
		}
		body, err = render(ctx, html)
		if ctx.Err() != nil {
			return PDFDownload{}, ctx.Err()
		}
		if errors.Is(err, ErrPDFTooLarge) {
			return PDFDownload{}, ErrPDFTooLarge
		}
		if err != nil {
			return PDFDownload{}, ErrPDFRender
		}
		if err := validatePDF(body); err != nil {
			return PDFDownload{}, err
		}
		pages := len(chromiumPage.FindAllIndex(body, 2))
		if pages == 0 {
			return PDFDownload{}, ErrPDFRender
		}
		if !doc.profileOrders.FitBaseResume || pages == 1 {
			break
		}
	}
	current, err := s.basePDFSource(ctx, token, profile, day, now)
	if err != nil {
		return PDFDownload{}, err
	}
	if !reflect.DeepEqual(source, current) {
		return PDFDownload{}, ErrConflict
	}
	return PDFDownload{Body: body, ContentDisposition: pdfDisposition(source.name.resolve(domain.DocumentKindResume, day))}, nil
}
