package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type PDFStyle struct {
	ThemeID, HeadFont, BodyFont string
}

type PDFRequest struct {
	TokenID, ProfileID, ApplicationID string
	Kind                              domain.DocumentKind
	Revision                          time.Time
	Style                             PDFStyle
}

type PDFDownload struct {
	ContentDisposition string
	Body               []byte
}

var (
	ErrPDFTooLarge = errors.New("PDF exceeds 16 MiB")
	ErrPDFRender   = errors.New("PDF rendering failed")
)

// RenderPDF runs a trusted renderer exactly once, outside transaction retries.
// The caller authenticates the request first and supplies the server's local
// clock. No bytes or file name leave this method until access is checked again.
func (s *Store) RenderPDF(ctx context.Context, req PDFRequest, now func() time.Time, render func(context.Context, DocumentRenderContext) ([]byte, error)) (PDFDownload, error) {
	style := req.Style
	if !pdfResourceID.MatchString(req.ProfileID) || !pdfResourceID.MatchString(req.ApplicationID) ||
		(req.Kind != domain.DocumentKindResume && req.Kind != domain.DocumentKindCoverLetter) ||
		req.Revision.IsZero() || req.Revision.Nanosecond()%1_000_000 != 0 ||
		(style.ThemeID != "" && !pdfResourceID.MatchString(style.ThemeID)) ||
		(style.HeadFont != "" && !validPDFFont(style.HeadFont)) ||
		(style.BodyFont != "" && !validPDFFont(style.BodyFont)) {
		return PDFDownload{}, ErrValidation
	}
	if render == nil || now == nil {
		return PDFDownload{}, ErrPDFRender
	}
	var before pdfRevision
	var doc DocumentRenderContext
	var name pdfName
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		start := now()
		if start.IsZero() {
			return ErrValidation
		}
		var err error
		before, err = s.pdfRevisionTx(ctx, tx, req, start)
		if err != nil {
			return err
		}
		if !before.documentID.Valid || !before.document.Valid {
			return ErrNotFound
		}
		if !before.document.Time.Equal(req.Revision) {
			return ErrConflict
		}
		if style.ThemeID != "" && !before.theme.Valid {
			return ErrNotFound
		}
		if err := s.documentRenderTx(ctx, tx, req.ApplicationID, req.ProfileID, req.Kind, start, style, &doc); err != nil {
			return err
		}
		// File names use the shared live name even for a sent snapshot.
		return tx.QueryRowContext(ctx, s.rebind(`SELECT a.company,a.role,
			COALESCE((SELECT value FROM "ProfileField" WHERE "key"='name'),''),
			COALESCE((SELECT value FROM "Setting" WHERE "key"='fileNamePattern'),?)
			FROM "Application" a WHERE a.id=?`), defaultPDFPattern, req.ApplicationID).
			Scan(&name.company, &name.role, &name.name, &name.pattern)
	})
	if err != nil {
		return PDFDownload{}, err
	}
	doc.arrange()
	body, err := render(ctx, doc)
	if err != nil {
		if ctx.Err() != nil {
			return PDFDownload{}, ctx.Err()
		}
		if errors.Is(err, ErrPDFTooLarge) {
			return PDFDownload{}, ErrPDFTooLarge
		}
		// Renderer diagnostics may contain private document text.
		return PDFDownload{}, ErrPDFRender
	}
	var finish time.Time
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		finish = now()
		if finish.IsZero() {
			return ErrValidation
		}
		after, err := s.pdfRevisionTx(ctx, tx, req, finish)
		if err != nil {
			return err
		}
		if !after.application.Time.Equal(before.application.Time) || after.documentID != before.documentID ||
			!after.document.Valid || !after.document.Time.Equal(req.Revision) ||
			after.theme.Valid != before.theme.Valid || !after.theme.Time.Equal(before.theme.Time) {
			return ErrConflict
		}
		return nil
	})
	if err != nil {
		return PDFDownload{}, err
	}
	if err := validatePDF(body); err != nil {
		return PDFDownload{}, err
	}
	return PDFDownload{Body: body, ContentDisposition: pdfDisposition(name.resolve(req.Kind, finish))}, nil
}

func validatePDF(body []byte) error {
	if len(body) > 16<<20 {
		return ErrPDFTooLarge
	}
	if !bytes.HasPrefix(body, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(body), []byte("%%EOF")) {
		return ErrPDFRender
	}
	return nil
}

type pdfRevision struct {
	application     timestamp
	documentID      sql.NullString
	document, theme nullTimestamp
}

// Distinguish an inaccessible application (404) from a document or selected
// theme that disappeared while its PDF was being rendered (409).
func (s *Store) pdfRevisionTx(ctx context.Context, tx *sql.Tx, req PDFRequest, at time.Time) (pdfRevision, error) {
	var current pdfRevision
	if err := s.requireActiveToken(ctx, tx, req.TokenID, at, false); err != nil {
		return current, err
	}
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT a."updatedAt",d.id,d."updatedAt",t."updatedAt"
		FROM "Application" a
		LEFT JOIN "Document" d ON d."applicationId"=a.id AND d.kind=?
		LEFT JOIN "Theme" t ON t.id=NULLIF(?, '')
		WHERE a.id=? AND a."profileId"=? AND a."archivedAt" IS NULL AND a."awaitingReview"=false`),
		req.Kind, req.Style.ThemeID, req.ApplicationID, req.ProfileID).
		Scan(&current.application, &current.documentID, &current.document, &current.theme)
	if err != nil {
		return pdfRevision{}, notFoundOrWrap("PDF scope", err)
	}
	return current, nil
}
