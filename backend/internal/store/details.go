package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Store) EditDetails(ctx context.Context, token, profile, app, key string, c domain.DetailEdit, now time.Time) (bool, error) {
	return s.applicationWrite(ctx, token, profile, app, key, "details", c, c.Revision, now, func(tx *sql.Tx, a domain.Application) error {
		// The print renderer reads these address fields live, even on sent letters.
		_, company := c.Changes["company"]
		_, location := c.Changes["location"]
		if (company || location) && a.SentAt != nil {
			return ErrConflict
		}
		generated := a.Title == "" || a.Title == trackedTitle(a.Role, a.Company)
		var columns []string
		var args []any
		set := func(column string, value any) {
			columns = append(columns, column+"=?")
			args = append(args, value)
		}
		for name, text := range c.Changes {
			switch name {
			case "company":
				a.Company = text
				set("company", text)
			case "role":
				a.Role = text
				set("role", text)
			case "location":
				set("location", text)
			case "salary":
				set("salary", text)
			case "mode":
				set("mode", text)
			case "postingUrl":
				set(`"postingUrl"`, text)
			case "deadline":
				a.Deadline = nil
				if text != "" {
					date, err := time.Parse("2006-01-02", text)
					if err != nil {
						return ErrValidation
					}
					a.Deadline = &date
				}
				set("deadline", nullTimestampArg(s.dialect, a.Deadline))
			default:
				return ErrValidation
			}
		}
		_, role := c.Changes["role"]
		if company || role {
			if strings.TrimSpace(a.Company) == "" && strings.TrimSpace(a.Role) == "" {
				return ErrValidation
			}
			if generated {
				set("title", trackedTitle(a.Role, a.Company))
			}
		}
		if !now.Truncate(time.Millisecond).After(a.UpdatedAt) {
			now = a.UpdatedAt.Add(time.Millisecond)
		}
		set(`"updatedAt"`, timestampArg(s.dialect, now))
		query := `UPDATE "Application" SET ` + strings.Join(columns, ",") + ` WHERE id=? AND "profileId"=?`
		result, err := tx.ExecContext(ctx, s.rebind(query), append(args, app, profile)...)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return ErrConflict
		}
		return err
	})
}
