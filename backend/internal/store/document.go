package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const documentSelect = `d."id", d."kind", d."units", d."themeId", d."writtenWith",
	d."trimmed", d."updatedAt", (SELECT COUNT(*) FROM "DocumentVersion" vc
	WHERE vc."documentId" = d."id")`

type documentRow struct {
	ID           sql.NullString
	Kind         sql.NullString
	Units        jsonColumn
	ThemeID      sql.NullString
	WrittenWith  sql.NullString
	Trimmed      jsonColumn
	UpdatedAt    nullTimestamp
	VersionCount sql.NullInt64
}

// ListDocuments returns document summaries in the web app's kind order. The
// Application left join distinguishes a visible application with no documents
// from an application outside the caller's scope.
func (s *Store) ListDocuments(
	ctx context.Context,
	applicationID string,
	profileID string,
) (items []domain.Document, err error) {
	if applicationID == "" || profileID == "" {
		return nil, fmt.Errorf("%w: application and profile are required", ErrValidation)
	}
	items = make([]domain.Document, 0, 3)
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT `+documentSelect+`
		FROM "Application" a
		LEFT JOIN "Document" d ON d."applicationId" = a."id"
		WHERE a."id" = ? AND a."profileId" = ?
		AND a."archivedAt" IS NULL AND a."awaitingReview" = false
		ORDER BY CASE d."kind" WHEN 'RESUME' THEN 1 WHEN 'COVER_LETTER' THEN 2
		WHEN 'EMAIL' THEN 3 ELSE 4 END`), applicationID, profileID)
	if err != nil {
		return nil, fmt.Errorf("list documents: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close document rows: %w", closeErr))
		}
	}()
	foundApplication := false
	for rows.Next() {
		foundApplication = true
		row, scanErr := scanDocumentRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if !row.ID.Valid {
			continue
		}
		document, documentErr := row.document(applicationID)
		if documentErr != nil {
			return nil, documentErr
		}
		items = append(items, document)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list document rows: %w", err)
	}
	if !foundApplication {
		return nil, ErrNotFound
	}
	return items, nil
}

// GetDocument returns one document and its current content inside the same
// application visibility scope used by ListDocuments.
func (s *Store) GetDocument(
	ctx context.Context,
	applicationID string,
	profileID string,
	kind domain.DocumentKind,
) (domain.Document, error) {
	return s.getDocument(ctx, s.db, applicationID, profileID, kind)
}

func (s *Store) getDocument(ctx context.Context, q rowQueryer, applicationID, profileID string, kind domain.DocumentKind) (domain.Document, error) {
	if applicationID == "" || profileID == "" {
		return domain.Document{}, fmt.Errorf("%w: application and profile are required", ErrValidation)
	}
	if _, err := domain.ParseDocumentKind(string(kind)); err != nil {
		return domain.Document{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	row, err := scanDocumentRow(q.QueryRowContext(ctx, s.rebind(`SELECT `+documentSelect+`
		FROM "Application" a
		JOIN "Document" d ON d."applicationId" = a."id"
		WHERE a."id" = ? AND a."profileId" = ? AND d."kind" = ?
		AND a."archivedAt" IS NULL AND a."awaitingReview" = false`),
		applicationID,
		profileID,
		string(kind),
	))
	if err != nil {
		return domain.Document{}, notFoundOrWrap("document", err)
	}
	return row.document(applicationID)
}

func scanDocumentRow(row rowScanner) (documentRow, error) {
	var result documentRow
	err := row.Scan(
		&result.ID,
		&result.Kind,
		&result.Units,
		&result.ThemeID,
		&result.WrittenWith,
		&result.Trimmed,
		&result.UpdatedAt,
		&result.VersionCount,
	)
	if err != nil {
		return documentRow{}, err
	}
	return result, nil
}

func (row documentRow) document(applicationID string) (domain.Document, error) {
	kind, err := domain.ParseDocumentKind(row.Kind.String)
	if err != nil {
		return domain.Document{}, err
	}
	var units []domain.DocumentUnit
	if row.Units.Valid {
		units = domain.ParseDocumentUnits(row.Units.Raw)
	}
	var trimmed []domain.TrimmedEntry
	if row.Trimmed.Valid {
		trimmed = domain.ParseTrimmedEntries(row.Trimmed.Raw)
	}
	return domain.Document{
		ID:            row.ID.String,
		ApplicationID: applicationID,
		Kind:          kind,
		Units:         units,
		ThemeID:       documentStringPointer(row.ThemeID),
		WrittenWith:   documentStringPointer(row.WrittenWith),
		Trimmed:       trimmed,
		UpdatedAt:     row.UpdatedAt.Time.UTC(),
		VersionCount:  int(row.VersionCount.Int64),
	}, nil
}

func documentStringPointer(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	text := value.String
	return &text
}

func documentVersionSelect(units string) string {
	return `v."id", ` + units + `, v."cause", v."detail", v."writtenWith",
		v."createdAt", d."id", d."kind"`
}

type documentVersionRow struct {
	ID          sql.NullString
	Units       jsonColumn
	Cause       sql.NullString
	Detail      sql.NullString
	WrittenWith sql.NullString
	CreatedAt   nullTimestamp
	DocumentID  string
	Kind        string
}

// ListDocumentVersions returns newest-first metadata without loading version units.
func (s *Store) ListDocumentVersions(
	ctx context.Context,
	applicationID string,
	profileID string,
	kind domain.DocumentKind,
) (items []domain.DocumentVersion, err error) {
	if applicationID == "" || profileID == "" {
		return nil, fmt.Errorf("%w: application and profile are required", ErrValidation)
	}
	if _, err := domain.ParseDocumentKind(string(kind)); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	items = make([]domain.DocumentVersion, 0)
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT `+documentVersionSelect(`NULL AS "units"`)+`
		FROM "Application" a
		JOIN "Document" d ON d."applicationId" = a."id"
		LEFT JOIN "DocumentVersion" v ON v."documentId" = d."id"
		WHERE a."id" = ? AND a."profileId" = ? AND d."kind" = ?
		AND a."archivedAt" IS NULL AND a."awaitingReview" = false
		ORDER BY v."createdAt" DESC`), applicationID, profileID, string(kind))
	if err != nil {
		return nil, fmt.Errorf("list document versions: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close document version rows: %w", closeErr))
		}
	}()
	foundDocument := false
	for rows.Next() {
		foundDocument = true
		row, scanErr := scanDocumentVersionRow(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		if !row.ID.Valid {
			continue
		}
		version, versionErr := row.documentVersion()
		if versionErr != nil {
			return nil, versionErr
		}
		items = append(items, version)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list document version rows: %w", err)
	}
	if !foundDocument {
		return nil, ErrNotFound
	}
	return items, nil
}

// GetDocumentVersion returns one version only when its document, kind,
// application, and profile scope all match the request.
func (s *Store) GetDocumentVersion(
	ctx context.Context,
	scope domain.DocumentVersionScope,
) (domain.DocumentVersion, error) {
	if scope.ApplicationID == "" || scope.ProfileID == "" || scope.VersionID == "" {
		return domain.DocumentVersion{}, fmt.Errorf("%w: application, profile, and version are required", ErrValidation)
	}
	if _, err := domain.ParseDocumentKind(string(scope.Kind)); err != nil {
		return domain.DocumentVersion{}, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	row, err := scanDocumentVersionRow(s.db.QueryRowContext(ctx, s.rebind(`SELECT `+documentVersionSelect(`v."units"`)+`
		FROM "Application" a
		JOIN "Document" d ON d."applicationId" = a."id"
		JOIN "DocumentVersion" v ON v."documentId" = d."id"
		WHERE a."id" = ? AND a."profileId" = ? AND d."kind" = ? AND v."id" = ?
		AND a."archivedAt" IS NULL AND a."awaitingReview" = false`),
		scope.ApplicationID,
		scope.ProfileID,
		string(scope.Kind),
		scope.VersionID,
	))
	if err != nil {
		return domain.DocumentVersion{}, notFoundOrWrap("document version", err)
	}
	return row.documentVersion()
}

func scanDocumentVersionRow(row rowScanner) (documentVersionRow, error) {
	var result documentVersionRow
	err := row.Scan(
		&result.ID,
		&result.Units,
		&result.Cause,
		&result.Detail,
		&result.WrittenWith,
		&result.CreatedAt,
		&result.DocumentID,
		&result.Kind,
	)
	if err != nil {
		return documentVersionRow{}, err
	}
	return result, nil
}

func (row documentVersionRow) documentVersion() (domain.DocumentVersion, error) {
	kind, err := domain.ParseDocumentKind(row.Kind)
	if err != nil {
		return domain.DocumentVersion{}, err
	}
	cause, err := domain.ParseVersionCause(row.Cause.String)
	if err != nil {
		return domain.DocumentVersion{}, err
	}
	var units []domain.DocumentUnit
	if row.Units.Valid {
		units = domain.ParseDocumentUnits(row.Units.Raw)
	}
	return domain.DocumentVersion{
		ID:          row.ID.String,
		DocumentID:  row.DocumentID,
		Kind:        kind,
		Units:       units,
		Cause:       cause,
		Detail:      row.Detail.String,
		WrittenWith: documentStringPointer(row.WrittenWith),
		CreatedAt:   row.CreatedAt.Time.UTC(),
	}, nil
}
