package store

import (
	"context"
	"database/sql"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Keep pending content isolated from normal document and version readers.
func (s *Store) AgentDocuments(ctx context.Context, profile, id string) (domain.AgentDocuments, error) {
	result := domain.AgentDocuments{CandidateID: id, ProfileID: profile, Documents: map[domain.DocumentKind][]domain.DocumentUnit{}}
	rows, err := s.db.QueryContext(ctx, s.rebind(`SELECT a.id,c."updatedAt",a."updatedAt",d.kind,d.units
	FROM "AgentCandidate" c JOIN "Application" a ON a.id=c."applicationId"
	LEFT JOIN "Document" d ON d."applicationId"=a.id
	WHERE a."profileId"=? AND c.id=? AND c.status='DRAFTED' AND a.origin='AGENT' AND a.status='DRAFT'
	AND a."awaitingReview"=true AND a."archivedAt" IS NULL AND a."sentAt" IS NULL`), profile, id)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var rev, app timestamp
		var kind sql.NullString
		var units jsonColumn
		if err := rows.Scan(&result.ApplicationID, &rev, &app, &kind, &units); err != nil {
			return result, err
		}
		result.Revision, result.ApplicationRevision = rev.Time.UTC(), app.Time.UTC()
		if !kind.Valid {
			continue
		}
		k, err := domain.ParseDocumentKind(kind.String)
		if err != nil || !units.Valid || len(units.Raw) > 512*1024 {
			return result, ErrConflict
		}
		content := domain.ParseDocumentUnits(units.Raw)
		if len(content) == 0 || len(content) > 500 {
			return result, ErrConflict
		}
		result.Documents[k] = content
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if result.ApplicationID == "" {
		return result, ErrNotFound
	}
	return result, nil
}

func (s *Store) AgentCandidates(ctx context.Context, profile, after string) ([]domain.AgentCandidate, error) {
	query := `SELECT c.id,c."updatedAt",substr(c.title,1,300),substr(c.company,1,300),substr(c.description,1,2000),p.score,c.status='DRAFTING'
	FROM "AgentCandidate" c JOIN "PostingScore" p ON p.source=c.source AND p."externalId"=c."externalId" AND p."profileId"=?
	WHERE c."applicationId" IS NULL AND c.status IN ('SCORED','DRAFTING') AND c.complete=true AND c."skipReason" IS NULL
	AND p.breakdown IS NOT NULL AND length(trim(c.description)) BETWEEN 1 AND 100000
	AND EXISTS (SELECT 1 FROM "AgentCandidateSearch" l JOIN "AgentSearch" a ON a.id=l."searchId"
	WHERE l."candidateId"=c.id AND a."profileId"=p."profileId" AND a."allProfiles"=false)`
	args := []any{profile}
	if after != "" {
		query += ` AND c.id<?`
		args = append(args, after)
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(query+` ORDER BY c.id DESC LIMIT 21`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.AgentCandidate{}
	for rows.Next() {
		var item domain.AgentCandidate
		var rev timestamp
		if err := rows.Scan(&item.CandidateID, &rev, &item.Title, &item.Company, &item.Excerpt, &item.Score, &item.Pending); err != nil {
			return nil, err
		}
		item.Revision = rev.Time.UTC()
		items = append(items, item)
	}
	return items, rows.Err()
}

// Scope by the actual draft. Candidate scores may describe a different profile.
func (s *Store) AgentDrafts(ctx context.Context, profile, after string) ([]domain.AgentDraft, error) {
	query := `SELECT c.id,a.id,c."updatedAt",a."updatedAt",c.title,c.company,c.place,c.source,substr(c.description,1,2000),
 (SELECT COUNT(*) FROM "Document" d WHERE d."applicationId"=a.id)
 FROM "AgentCandidate" c JOIN "Application" a ON a.id=c."applicationId"
 WHERE a."profileId"=? AND c.status='DRAFTED' AND a.origin='AGENT' AND a.status='DRAFT'
 AND a."awaitingReview"=true AND a."archivedAt" IS NULL AND a."sentAt" IS NULL`
	args := []any{profile}
	if after != "" {
		query += ` AND c.id<?`
		args = append(args, after)
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(query+` ORDER BY c.id DESC LIMIT 21`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.AgentDraft{}
	for rows.Next() {
		var d domain.AgentDraft
		var rev, app timestamp
		if err := rows.Scan(&d.CandidateID, &d.ApplicationID, &rev, &app, &d.Title, &d.Company, &d.Place, &d.Source, &d.Excerpt, &d.Documents); err != nil {
			return nil, err
		}
		d.Revision, d.ApplicationRevision = rev.Time.UTC(), app.Time.UTC()
		items = append(items, d)
	}
	return items, rows.Err()
}
