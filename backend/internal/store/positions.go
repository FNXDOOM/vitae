package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const visiblePosition = `"applicationId" IS NULL AND "dismissedAt" IS NULL AND "mergedIntoId" IS NULL AND "archivedAt" IS NULL AND "removedAt" IS NULL`

// Posting marks are shared. Only the score belongs to the chosen profile.
func (s *Store) Positions(ctx context.Context, profile, after string, saved bool) ([]domain.Position, error) {
	query := `SELECT p.id,p.title,p.company,p.place,p.source,p.salary,substr(p.description,1,10000),
		p.complete AND length(p.description)<=10000,p.url,p.remote,sc.score,p."postedAt",p."updatedAt"
		FROM "Posting" p JOIN "Profile" f ON f.id=?
		LEFT JOIN "PostingScore" sc ON sc."profileId"=f.id AND sc.source=p.source AND sc."externalId"=p."externalId"
		WHERE ` + visiblePosition + ` AND (p."savedAt" IS NOT NULL)=?`
	args := []any{profile, saved}
	if after != "" {
		query += ` AND p.id<?`
		args = append(args, after)
	}
	rows, err := s.db.QueryContext(ctx, s.rebind(query+` ORDER BY p.id DESC LIMIT 21`), args...)
	if err != nil {
		return nil, fmt.Errorf("list positions: %w", err)
	}
	defer rows.Close()
	items := []domain.Position{}
	for rows.Next() {
		var item domain.Position
		var posted nullTimestamp
		var revision timestamp
		if err := rows.Scan(&item.ID, &item.Title, &item.Company, &item.Location, &item.Source, &item.Salary, &item.Description, &item.Complete, &item.URL, &item.Remote, &item.Score, &posted, &revision); err != nil {
			return nil, err
		}
		item.PostedAt, item.Revision = posted.Pointer(), revision.Time.UTC()
		if item.Score != nil && (*item.Score < 0 || *item.Score > 100) {
			item.Score = nil
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Store) requireProfileWriter(ctx context.Context, tx *sql.Tx, token, profile string, now time.Time) error {
	return s.requireProfileAccess(ctx, tx, token, profile, now, false)
}

func (s *Store) requireProfileAccess(ctx context.Context, tx *sql.Tx, token, profile string, now time.Time, updateProfile bool) error {
	if err := s.requireWritableToken(ctx, tx, token, now); err != nil {
		return err
	}
	return s.lockProfile(ctx, tx, profile, updateProfile)
}

func (s *Store) requireWritableToken(ctx context.Context, tx *sql.Tx, token string, now time.Time) error {
	return s.requireActiveToken(ctx, tx, token, now, true)
}

func (s *Store) requireActiveToken(ctx context.Context, tx *sql.Tx, token string, now time.Time, write bool) error {
	query := `SELECT t."expiresAt" FROM "PersonalToken" t WHERE t.id=?`
	if strings.HasPrefix(token, "web_") {
		query = `SELECT "expiresAt" FROM "GoWebSession" WHERE id=?`
	} else if write {
		query += ` AND t."readOnly"=false`
	}
	if s.dialect == DialectPostgres {
		query += ` FOR SHARE`
	}
	var expiry nullTimestamp
	err := tx.QueryRowContext(ctx, s.rebind(query), token).Scan(&expiry)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrUnauthorized
	}
	if err != nil {
		return err
	}
	if expiry.Valid && !expiry.Time.After(now) {
		return ErrUnauthorized
	}
	return nil
}

func (s *Store) lockProfile(ctx context.Context, tx *sql.Tx, profile string, updateProfile bool) error {
	var id string
	profileQuery := `SELECT id FROM "Profile" WHERE id=?`
	if s.dialect == DialectPostgres {
		// Settings writers must not both take shared locks and then
		// deadlock upgrading them when ordering different sections.
		if updateProfile {
			profileQuery += ` FOR UPDATE`
		} else {
			profileQuery += ` FOR SHARE`
		}
	}
	if err := tx.QueryRowContext(ctx, s.rebind(profileQuery), profile).Scan(&id); err != nil {
		return notFoundOrWrap("profile", err)
	}
	return nil
}

func (s *Store) SetPositionSaved(ctx context.Context, token, profile, id string, revision, now time.Time, saved bool) error {
	return s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		if err := s.requireProfileWriter(ctx, tx, token, profile, now); err != nil {
			return err
		}
		return s.markPosition(ctx, tx, id, revision, now, "", saved)
	})
}

func (s *Store) markPosition(ctx context.Context, tx *sql.Tx, id string, revision, now time.Time, app string, saved bool) error {
	// Older SQLite rows have several timestamp encodings. Compare instants
	// under the write lock rather than comparing formatted strings.
	lock := `SELECT "updatedAt" FROM "Posting" WHERE id=? AND ` + visiblePosition
	if s.dialect == DialectPostgres {
		lock += ` FOR UPDATE`
	}
	var current timestamp
	err := tx.QueryRowContext(ctx, s.rebind(lock), id).Scan(&current)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if !current.Time.Equal(revision) {
		return ErrConflict
	}
	next := now.Truncate(time.Millisecond)
	if !next.After(revision) {
		next = revision.Add(time.Millisecond)
	}
	query := `UPDATE "Posting" SET "updatedAt"=?`
	args := []any{timestampArg(s.dialect, next)}
	stamp := timestampArg(s.dialect, now)
	if app != "" {
		query += `, "seenAt"=?, "applicationId"=? WHERE `
		args = append(args, stamp, app)
	} else if saved {
		query += `, "seenAt"=?, "savedAt"=? WHERE "savedAt" IS NULL AND `
		args = append(args, stamp, stamp)
	} else {
		query += `, "savedAt"=NULL WHERE "savedAt" IS NOT NULL AND `
	}
	query += visiblePosition + ` AND id=?`
	args = append(args, id)
	res, err := tx.ExecContext(ctx, s.rebind(query), args...)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) positionDraft(ctx context.Context, tx *sql.Tx, input *domain.TrackedApplication) error {
	var revision timestamp
	var remote sql.NullBool
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT company,title,place,salary,url,description,remote,"updatedAt"
		FROM "Posting" WHERE id=? AND `+visiblePosition), input.PositionID).
		Scan(&input.Company, &input.Role, &input.Location, &input.Salary, &input.PostingURL, &input.Posting, &remote, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	if revision.Time.UTC().Format(time.RFC3339Nano) != input.PositionRevision || input.Status != domain.StatusDraft {
		return ErrConflict
	}
	// Imported postings did not pass through the mobile creation validator.
	if strings.TrimSpace(input.Company) == "" && strings.TrimSpace(input.Role) == "" || utf8.RuneCountInString(input.Posting) > 100000 {
		return ErrConflict
	}
	for _, value := range []string{input.Company, input.Role, input.Location, input.Salary} {
		if utf8.RuneCountInString(value) > 200 {
			return ErrConflict
		}
	}
	input.Mode = ""
	if remote.Valid && remote.Bool {
		input.Mode = "Remote"
	}
	var duplicate int
	if input.PostingURL != "" {
		link, parseErr := url.Parse(input.PostingURL)
		if parseErr != nil || link.Hostname() == "" || link.User != nil || (link.Scheme != "https" && link.Scheme != "http") || utf8.RuneCountInString(input.PostingURL) > 2000 {
			return ErrConflict
		}
		err = tx.QueryRowContext(ctx, s.rebind(`SELECT 1 FROM "Application" WHERE "profileId"=? AND "postingUrl"=? LIMIT 1`), input.ProfileID, input.PostingURL).Scan(&duplicate)
		if err == nil {
			return ErrConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	}
	return nil
}
