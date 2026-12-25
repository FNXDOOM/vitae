package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const experienceQuery = `SELECT id,role,company,location,descriptor,bullets,
	"startYear","startMonth","endYear","endMonth","current",volunteering,"updatedAt"
	FROM "Experience" WHERE "profileId"=?`

func scanExperience(row rowScanner) (domain.Experience, error) {
	var item domain.Experience
	var rev timestamp
	err := row.Scan(&item.ID, &item.Role, &item.Company, &item.Location, &item.Descriptor, &item.Bullets,
		&item.StartYear, &item.StartMonth, &item.EndYear, &item.EndMonth, &item.Current, &item.Volunteering, &rev)
	item.Revision = rev.Time.UTC()
	return item, err
}

func (s *Store) ProfileExperience(ctx context.Context, profile, after string) (domain.ExperiencePage, error) {
	const size = 25
	var page domain.ExperiencePage
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		page = domain.ExperiencePage{ProfileID: profile}
		var exists string
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM "Profile" WHERE id=?`), profile).Scan(&exists); err != nil {
			return notFoundOrWrap("profile", err)
		}
		items, err := querySnapshotRows(ctx, s, tx, experienceQuery+` AND id>? ORDER BY id LIMIT ?`, []any{profile, after, size + 1}, scanExperience)
		if err != nil {
			return err
		}
		if len(items) > size {
			page.NextCursor = &items[size-1].ID
			items = items[:size]
		}
		page.Items = items
		return nil
	})
	return page, err
}

func (s *Store) ChangeExperience(ctx context.Context, token, profile, key string, edit domain.ExperienceEdit, now time.Time) (bool, error) {
	validDate := func(n *int, min, max int) bool { return n == nil || (*n >= min && *n <= max) }
	if !validBasicText(edit.Role, 200) || !validBasicText(edit.Company, 200) || !validBasicText(edit.Location, 200) ||
		!validBasicText(edit.Descriptor, 300) || !validBasicText(edit.Bullets, 10000) ||
		!validDate(edit.StartYear, 1900, 2100) || !validDate(edit.EndYear, 1900, 2100) ||
		!validDate(edit.StartMonth, 1, 12) || !validDate(edit.EndMonth, 1, 12) {
		return false, ErrValidation
	}
	return s.applicationWrite(ctx, token, profile, "", key, "experience", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		const where = ` WHERE "profileId"=? AND id=?`
		query := `SELECT "updatedAt" FROM "Experience"` + where
		if s.dialect == DialectPostgres {
			query += ` FOR UPDATE`
		}
		var current timestamp
		err := tx.QueryRowContext(ctx, s.rebind(query), profile, edit.ID).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if !current.Time.Equal(edit.Revision) {
			return ErrConflict
		}
		next := now.Truncate(time.Millisecond)
		if !next.After(current.Time) {
			next = current.Time.Add(time.Millisecond)
		}
		_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Experience" SET role=?,company=?,location=?,descriptor=?,bullets=?,
			"startYear"=?,"startMonth"=?,"endYear"=?,"endMonth"=?,"current"=?,"updatedAt"=?`+where),
			edit.Role, edit.Company, edit.Location, edit.Descriptor, edit.Bullets,
			edit.StartYear, edit.StartMonth, edit.EndYear, edit.EndMonth, edit.Current, timestampArg(s.dialect, next), profile, edit.ID)
		return err
	})
}
