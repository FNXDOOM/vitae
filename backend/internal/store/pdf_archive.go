package store

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"golang.org/x/text/unicode/norm"
)

const (
	maxArchiveDocuments = 100
	maxArchiveBytes     = 32 << 20
)

type archiveEntry struct {
	application, document, company, role string
	kind                                 domain.DocumentKind
	appRevision, revision                timestamp
}

type archivePlan struct {
	entries []archiveEntry
	name    pdfName
}

func (s *Store) archivePlanTx(
	ctx context.Context,
	tx *sql.Tx,
	profile string,
) (archivePlan, error) {
	var plan archivePlan
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT
		COALESCE((SELECT value FROM "ProfileField" WHERE "key"='name'),''),
		COALESCE((SELECT value FROM "Setting" WHERE "key"='fileNamePattern'),?)
		FROM "Profile" WHERE id=?`), defaultPDFPattern, profile).Scan(&plan.name.name, &plan.name.pattern)
	if err != nil {
		return plan, notFoundOrWrap("archive profile", err)
	}
	plan.entries, err = querySnapshotRows(
		ctx, s, tx,
		`SELECT a.id,d.id,a.company,a.role,d.kind,a."updatedAt",d."updatedAt"
		FROM "Application" a JOIN "Document" d ON d."applicationId"=a.id
		WHERE a."profileId"=? AND a."archivedAt" IS NULL AND a."awaitingReview"=false
		AND d.kind IN ('RESUME','COVER_LETTER')
		ORDER BY a."createdAt",a.id,CASE WHEN d.kind='RESUME' THEN 0 ELSE 1 END LIMIT ?`,
		[]any{profile, maxArchiveDocuments + 1},
		func(row rowScanner) (archiveEntry, error) {
			var item archiveEntry
			err := row.Scan(&item.application, &item.document, &item.company, &item.role,
				&item.kind, &item.appRevision, &item.revision)
			return item, err
		},
	)
	return plan, err
}

// Reserve room for ".pdf" and collision suffixes on byte-limited file systems.
func archiveComponent(raw, fallback string) string {
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) || strings.ContainsRune(`\/:*?"<>|`, r) {
			return ' '
		}
		return r
	}, norm.NFC.String(raw))
	clean = strings.Trim(strings.Join(strings.Fields(clean), " "), " .")
	for i := range clean {
		if i >= 232 {
			clean = strings.TrimRight(clean[:i], " .")
			break
		}
	}
	if clean == "" {
		return fallback
	}
	stem, _, _ := strings.Cut(clean, ".")
	if pdfReserved.MatchString(strings.TrimSpace(norm.NFKC.String(stem))) {
		return "_" + clean
	}
	return clean
}

func (a archivePlan) path(item archiveEntry, day time.Time, taken map[string]bool) string {
	name := a.name
	name.company, name.role = item.company, item.role
	folder := archiveComponent(item.company, "No company")
	base := archiveComponent(strings.TrimSuffix(name.resolve(item.kind, day), ".pdf"), "untitled")
	prefix := folder + "/" + base
	candidate := prefix + ".pdf"
	for n := 2; taken[strings.ToLower(candidate)]; n++ {
		candidate = fmt.Sprintf("%s (%d).pdf", prefix, n)
	}
	taken[strings.ToLower(candidate)] = true
	return candidate
}

type archiveBuffer struct{ data bytes.Buffer }

func (b *archiveBuffer) Write(p []byte) (int, error) {
	if len(p) > maxArchiveBytes-b.data.Len() {
		return 0, ErrPDFTooLarge
	}
	return b.data.Write(p)
}

func archiveDigest(doc DocumentRenderContext) ([32]byte, error) {
	input, err := json.Marshal(doc)
	return sha256.Sum256(input), err
}

// RenderPDFArchive keeps no files or download tokens. Render one document at a
// time outside transactions, then recheck every rendered input in one snapshot.
func (s *Store) RenderPDFArchive(
	ctx context.Context,
	token, profile string,
	now func() time.Time,
	render func(context.Context, []byte) ([]byte, error),
) (PDFDownload, error) {
	if token == "" || !pdfResourceID.MatchString(profile) || now == nil || render == nil {
		return PDFDownload{}, ErrValidation
	}
	day := now()
	var plan archivePlan
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, token, now(), false); err != nil {
			return err
		}
		var err error
		plan, err = s.archivePlanTx(ctx, tx, profile)
		return err
	})
	if err != nil {
		return PDFDownload{}, err
	}
	if len(plan.entries) == 0 {
		return PDFDownload{}, ErrNotFound
	}
	if len(plan.entries) > maxArchiveDocuments {
		return PDFDownload{}, ErrPDFTooLarge
	}

	var buf archiveBuffer
	writer := zip.NewWriter(&buf)
	taken := make(map[string]bool)
	digests := make([][32]byte, len(plan.entries))
	for i, item := range plan.entries {
		if err := ctx.Err(); err != nil {
			return PDFDownload{}, err
		}
		req := PDFRequest{TokenID: token, ProfileID: profile, ApplicationID: item.application,
			Kind: item.kind, Revision: item.revision.Time}
		pdf, err := s.RenderPDF(ctx, req, now, func(ctx context.Context, doc DocumentRenderContext) ([]byte, error) {
			digest, err := archiveDigest(doc)
			if err != nil {
				return nil, err
			}
			digests[i] = digest
			html, err := doc.PrintHTML()
			if err != nil {
				return nil, err
			}
			return render(ctx, html)
		})
		if err != nil {
			return PDFDownload{}, err
		}
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: plan.path(item, day, taken), Method: zip.Store, Modified: day})
		if err != nil {
			return PDFDownload{}, err
		}
		if _, err := entry.Write(pdf.Body); err != nil {
			return PDFDownload{}, err
		}
	}
	if err := writer.Close(); err != nil {
		return PDFDownload{}, err
	}
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireActiveToken(ctx, tx, token, now(), false); err != nil {
			return err
		}
		final, err := s.archivePlanTx(ctx, tx, profile)
		if err != nil {
			return err
		}
		if final.name != plan.name || !slices.Equal(final.entries, plan.entries) {
			return ErrConflict
		}
		for i, item := range plan.entries {
			var doc DocumentRenderContext
			if err := s.documentRenderTx(ctx, tx, item.application, profile, item.kind, day, PDFStyle{}, &doc); err != nil {
				return err
			}
			doc.arrange()
			digest, err := archiveDigest(doc)
			if err != nil {
				return err
			}
			if digests[i] != digest {
				return ErrConflict
			}
		}
		return s.requireActiveToken(ctx, tx, token, now(), false)
	})
	if err != nil {
		return PDFDownload{}, err
	}
	if err := ctx.Err(); err != nil {
		return PDFDownload{}, err
	}
	filename := "dossier-pdfs-" + day.Format(time.DateOnly) + ".zip"
	return PDFDownload{ContentDisposition: pdfDisposition(filename), Body: buf.data.Bytes()}, nil
}
