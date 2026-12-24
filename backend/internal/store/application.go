package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const applicationColumns = `"id", "profileId", "title", "company", "role", "location", "mode",
	"salary", "postingUrl", "status", "furthestStage", "sentAt", "sentVia", "nextInterviewAt",
	"deadline", "createdAt", "updatedAt", "boardSort"`

// ListProfiles returns profiles in the same order as the web app, creating the
// default profile when an empty installation has none.
func (s *Store) ListProfiles(ctx context.Context, now time.Time) ([]domain.Profile, error) {
	profiles := []domain.Profile{}
	err := s.inTransaction(ctx, func(transaction *sql.Tx) error {
		if _, err := s.firstProfileID(ctx, transaction, now); err != nil {
			return err
		}
		rows, err := transaction.QueryContext(ctx, `SELECT "id", "name", "headline"
			FROM "Profile" ORDER BY "sort", "createdAt"`)
		if err != nil {
			return fmt.Errorf("list profiles: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var profile domain.Profile
			if err := rows.Scan(&profile.ID, &profile.Name, &profile.Headline); err != nil {
				return fmt.Errorf("scan profile: %w", err)
			}
			profiles = append(profiles, profile)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("list profiles: %w", err)
		}
		return nil
	})
	return profiles, err
}

func (s *Store) firstProfileID(ctx context.Context, transaction *sql.Tx, now time.Time) (string, error) {
	if s.dialect == DialectPostgres {
		if _, err := transaction.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtext('dossier-first-profile'))"); err != nil {
			return "", fmt.Errorf("lock first profile: %w", err)
		}
	}
	var id string
	err := transaction.QueryRowContext(ctx, `SELECT "id" FROM "Profile" ORDER BY "sort", "createdAt" LIMIT 1`).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("find first profile: %w", err)
	}
	id, err = randomid.New("profile_")
	if err != nil {
		return "", err
	}
	insert := s.rebind(`INSERT INTO "Profile" (
		"id", "name", "sort", "headline", "summary", "createdAt", "updatedAt"
	) VALUES (?, 'My profile', 0, '', '', ?, ?)`)
	if _, err := transaction.ExecContext(
		ctx,
		insert,
		id,
		timestampArg(s.dialect, now),
		timestampArg(s.dialect, now),
	); err != nil {
		return "", fmt.Errorf("create first profile: %w", err)
	}
	return id, nil
}

// ListApplications returns one stable, explicitly scoped keyset page.
func (s *Store) ListApplications(ctx context.Context, filter domain.ApplicationFilter) (page domain.ApplicationPage, err error) {
	page.Items = []domain.Application{}
	if filter.ProfileID == "" {
		return page, fmt.Errorf("%w: profileId is required", ErrValidation)
	}
	limit := filter.Limit
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 100 {
		return page, fmt.Errorf("%w: limit must be between 1 and 100", ErrValidation)
	}
	query := `SELECT ` + applicationColumns + ` FROM "Application"
		WHERE "profileId" = ? AND "archivedAt" IS NULL AND "awaitingReview" = ?`
	args := []any{filter.ProfileID, false}
	if filter.Status != nil {
		query += ` AND "status" = ?`
		args = append(args, filter.Status.String())
	}
	if filter.Search != "" {
		pattern := "%" + escapeLike(strings.ToLower(filter.Search)) + "%"
		query += ` AND (LOWER("company") LIKE ? ESCAPE '~'
			OR LOWER("role") LIKE ? ESCAPE '~' OR LOWER("title") LIKE ? ESCAPE '~')`
		args = append(args, pattern, pattern, pattern)
	}
	if filter.Cursor != nil {
		query += ` AND ("updatedAt" < ? OR ("updatedAt" = ? AND "id" < ?))`
		args = append(
			args,
			timestampArg(s.dialect, filter.Cursor.UpdatedAt),
			timestampArg(s.dialect, filter.Cursor.UpdatedAt),
			filter.Cursor.ID,
		)
	}
	query += ` ORDER BY "updatedAt" DESC, "id" DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, s.rebind(query), args...)
	if err != nil {
		return page, fmt.Errorf("list applications: %w", err)
	}
	defer func() {
		if closeErr := rows.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close application rows: %w", closeErr))
		}
	}()
	items := make([]domain.Application, 0, limit)
	for rows.Next() {
		application, scanErr := scanApplication(rows)
		if scanErr != nil {
			return page, scanErr
		}
		items = append(items, application)
	}
	if err := rows.Err(); err != nil {
		return page, fmt.Errorf("list applications: %w", err)
	}
	if len(items) > limit {
		last := items[limit-1]
		cursor, encodeErr := domain.EncodeCursor(domain.ApplicationCursor{UpdatedAt: last.UpdatedAt, ID: last.ID})
		if encodeErr != nil {
			return page, encodeErr
		}
		page.NextCursor = &cursor
		items = items[:limit]
	}
	page.Items = items
	return page, nil
}

func escapeLike(value string) string {
	replacer := strings.NewReplacer("~", "~~", "%", "~%", "_", "~_")
	return replacer.Replace(value)
}

// GetApplication loads an application only inside the requested profile scope.
func (s *Store) GetApplication(ctx context.Context, id, profileID string) (domain.Application, error) {
	return s.queryApplication(ctx, s.db, id, profileID, false)
}

func (s *Store) queryApplication(
	ctx context.Context,
	queryer rowQueryer,
	id string,
	profileID string,
	forUpdate bool,
) (domain.Application, error) {
	query := `SELECT ` + applicationColumns + ` FROM "Application" WHERE "id" = ?
		AND "archivedAt" IS NULL AND "awaitingReview" = false`
	args := []any{id}
	if profileID != "" {
		query += ` AND "profileId" = ?`
		args = append(args, profileID)
	}
	if forUpdate && s.dialect == DialectPostgres {
		query += " FOR UPDATE"
	}
	application, err := scanApplication(queryer.QueryRowContext(ctx, s.rebind(query), args...))
	if err != nil {
		return domain.Application{}, notFoundOrWrap("application", err)
	}
	return application, nil
}

func scanApplication(row rowScanner) (domain.Application, error) {
	var application domain.Application
	var profileID sql.NullString
	var status string
	var furthestStage sql.NullString
	var sentAt nullTimestamp
	var sentVia sql.NullString
	var nextInterviewAt nullTimestamp
	var deadline nullTimestamp
	var createdAt timestamp
	var updatedAt timestamp
	var boardSort sql.NullInt64
	err := row.Scan(
		&application.ID,
		&profileID,
		&application.Title,
		&application.Company,
		&application.Role,
		&application.Location,
		&application.Mode,
		&application.Salary,
		&application.PostingURL,
		&status,
		&furthestStage,
		&sentAt,
		&sentVia,
		&nextInterviewAt,
		&deadline,
		&createdAt,
		&updatedAt,
		&boardSort,
	)
	if err != nil {
		return domain.Application{}, err
	}
	application.Status, err = domain.ParseStatus(status)
	if err != nil {
		return domain.Application{}, err
	}
	if profileID.Valid {
		value := profileID.String
		application.ProfileID = &value
	}
	if furthestStage.Valid {
		stage, parseErr := domain.ParseFunnelStage(furthestStage.String)
		if parseErr != nil {
			return domain.Application{}, parseErr
		}
		application.FurthestStage = &stage
	}
	application.SentAt = sentAt.Pointer()
	if sentVia.Valid {
		value := sentVia.String
		application.SentVia = &value
	}
	application.NextInterviewAt = nextInterviewAt.Pointer()
	application.Deadline = deadline.Pointer()
	application.CreatedAt = createdAt.Time
	application.UpdatedAt = updatedAt.Time
	if boardSort.Valid {
		value := int(boardSort.Int64)
		application.BoardSort = &value
	}
	return application, nil
}

func stageArg(stage *domain.FunnelStage) any {
	if stage == nil {
		return nil
	}
	return stage.String()
}
