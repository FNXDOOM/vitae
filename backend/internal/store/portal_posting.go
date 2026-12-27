package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

func portalNullableTime(value *time.Time, dialect Dialect) any {
	if value == nil {
		return nil
	}
	return timestampArg(dialect, *value)
}
func portalNullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}
func portalNullableRemote(value *bool) any {
	if value == nil {
		return nil
	}
	return *value
}
func columnNullableInt(p *jobsearch.Pay, lower bool) any {
	if p == nil {
		return nil
	}
	if lower {
		return portalNullableInt(p.Min)
	}
	return portalNullableInt(p.Max)
}
func columnPayCurrency(p *jobsearch.Pay) string {
	if p == nil {
		return ""
	}
	return p.Currency
}
func columnPayPeriod(p *jobsearch.Pay) string {
	if p == nil {
		return ""
	}
	return p.Period
}
func parsedNullableTime(value any, dst **time.Time) error {
	if value == nil {
		return nil
	}
	parsed, err := parseTimestamp(value)
	if err != nil {
		return err
	}
	parsed = parsed.UTC()
	*dst = &parsed
	return nil
}

type portalExisting struct {
	ID                            string
	Complete                      bool
	Dismissed, Removed, LastFound *time.Time
	MergedInto                    sql.NullString
	Posting                       jobsearch.FoundPosting
}

func (s *Store) portalExistingByID(ctx context.Context, tx *sql.Tx, source, external string) (portalExisting, error) {
	var row portalExisting
	var remote sql.NullBool
	var dismissed, removed, lastFound any
	query := `SELECT id,source,"externalId",title,company,place,remote,salary,"postedAt",description,complete,"dismissedAt","removedAt","lastFoundAt","mergedIntoId" FROM "Posting" WHERE source=? AND "externalId"=?`
	if s.dialect == DialectPostgres {
		query += " FOR UPDATE"
	}
	err := tx.QueryRowContext(ctx, s.rebind(query), source, external).Scan(&row.ID, &row.Posting.Source, &row.Posting.ExternalID, &row.Posting.Title, &row.Posting.Company, &row.Posting.Place, &remote, &row.Posting.Salary, &row.Posting.PostedAt, &row.Posting.Description, &row.Complete, &dismissed, &removed, &lastFound, &row.MergedInto)
	if remote.Valid {
		value := remote.Bool
		row.Posting.Remote = &value
	}
	if err == nil {
		for _, field := range []struct {
			target **time.Time
			value  any
		}{{&row.Dismissed, dismissed}, {&row.Removed, removed}, {&row.LastFound, lastFound}} {
			if err := parsedNullableTime(field.value, field.target); err != nil {
				return row, err
			}
		}
	}
	return row, err
}

func (s *Store) portalSameJob(ctx context.Context, tx *sql.Tx, p jobsearch.FoundPosting) (string, error) {
	company := jobsearch.CompanyKey(p.Company)
	if company == "" {
		return "", nil
	}
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT id,title,company,place,remote,url,description FROM "Posting" WHERE "matchCompany"=? AND "mergedIntoId" IS NULL ORDER BY "createdAt",id LIMIT 200`), company)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var other jobsearch.FoundPosting
		var remote sql.NullBool
		if err := rows.Scan(&id, &other.Title, &other.Company, &other.Place, &remote, &other.URL, &other.Description); err != nil {
			return "", err
		}
		if remote.Valid {
			value := remote.Bool
			other.Remote = &value
		}
		if jobsearch.SameJob(p, other) != 0 {
			return id, nil
		}
	}
	return "", rows.Err()
}

func (s *Store) keepPortalPosting(ctx context.Context, tx *sql.Tx, searchID string, p jobsearch.FoundPosting, at time.Time) error {
	current, err := s.portalExistingByID(ctx, tx, p.Source, p.ExternalID)
	if errors.Is(err, sql.ErrNoRows) {
		merge, err := s.portalSameJob(ctx, tx, p)
		if err != nil {
			return err
		}
		id, err := randomid.New("post_")
		if err != nil {
			return err
		}
		var merged any
		if merge != "" {
			merged = merge
		}
		_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "Posting" (id,source,"externalId",title,company,place,remote,salary,"salaryMin","salaryMax","salaryCurrency","salaryPeriod","postedAt",url,via,description,complete,"lastFoundAt","mergedIntoId","matchCompany","createdAt","updatedAt") VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`), id, p.Source, p.ExternalID, p.Title, p.Company, p.Place, portalNullableRemote(p.Remote), p.Salary, columnNullableInt(p.Pay, true), columnNullableInt(p.Pay, false), columnPayCurrency(p.Pay), columnPayPeriod(p.Pay), portalNullableTime(p.PostedAt, s.dialect), p.URL, p.Via, p.Description, p.Complete, timestampArg(s.dialect, at), merged, jobsearch.CompanyKey(p.Company), timestampArg(s.dialect, at), timestampArg(s.dialect, at))
		if err != nil {
			return err
		}
		current = portalExisting{ID: id, Complete: p.Complete, MergedInto: sql.NullString{String: merge, Valid: merge != ""}}
	} else if err != nil {
		return err
	}
	shown := current.ID
	if current.MergedInto.Valid && current.MergedInto.String != "" {
		shown = current.MergedInto.String
	}
	if current.Complete && !p.Complete {
		p.Description = current.Posting.Description
		p.Complete = true
	}
	query := `UPDATE "Posting" SET title=?,company=?,place=?,remote=?,salary=?,"salaryMin"=?,"salaryMax"=?,"salaryCurrency"=?,"salaryPeriod"=?,"postedAt"=?,url=?,via=?,description=?,complete=?,"lastFoundAt"=?,"matchCompany"=?,"updatedAt"=? WHERE id=?`
	if current.Dismissed != nil || current.Removed != nil {
		query = `UPDATE "Posting" SET "lastFoundAt"=?,"updatedAt"=? WHERE id=?`
	}
	if current.Dismissed != nil || current.Removed != nil {
		if current.LastFound != nil && current.LastFound.After(at) {
			return nil
		}
		_, err = tx.ExecContext(ctx, s.rebind(query), timestampArg(s.dialect, at), timestampArg(s.dialect, at), current.ID)
	} else {
		latest := at
		if current.LastFound != nil && current.LastFound.After(at) {
			latest = *current.LastFound
		}
		_, err = tx.ExecContext(ctx, s.rebind(query), p.Title, p.Company, p.Place, portalNullableRemote(p.Remote), p.Salary, columnNullableInt(p.Pay, true), columnNullableInt(p.Pay, false), columnPayCurrency(p.Pay), columnPayPeriod(p.Pay), portalNullableTime(p.PostedAt, s.dialect), p.URL, p.Via, p.Description, p.Complete, timestampArg(s.dialect, latest), jobsearch.CompanyKey(p.Company), timestampArg(s.dialect, at), current.ID)
	}
	if err != nil {
		return err
	}
	if shown != current.ID {
		if err := s.fillPortalShown(ctx, tx, shown, p, at); err != nil {
			return err
		}
	}
	link, err := randomid.New("find_")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "PostingFind" (id,"postingId","searchId",portal,"foundAt") VALUES (?,?,?,?,?) ON CONFLICT("postingId","searchId") DO NOTHING`), link, shown, searchID, p.Source, timestampArg(s.dialect, at))
	return err
}

func (s *Store) fillPortalShown(ctx context.Context, tx *sql.Tx, id string, p jobsearch.FoundPosting, at time.Time) error {
	var complete bool
	var description, salary string
	var posted, remote, dismissed, removed, lastFound any
	query := `SELECT complete,description,salary,"postedAt",remote,"dismissedAt","removedAt","lastFoundAt" FROM "Posting" WHERE id=?`
	if s.dialect == DialectPostgres {
		query += " FOR UPDATE"
	}
	if err := tx.QueryRowContext(ctx, s.rebind(query), id).Scan(&complete, &description, &salary, &posted, &remote, &dismissed, &removed, &lastFound); err != nil {
		return err
	}
	fields := []string{}
	values := []any{}
	var later *time.Time
	if err := parsedNullableTime(lastFound, &later); err != nil {
		return err
	}
	if later == nil || later.Before(at) {
		fields = append(fields, `"lastFoundAt"=?`)
		values = append(values, timestampArg(s.dialect, at))
	}
	if dismissed == nil && removed == nil {
		if !complete && (p.Complete || utf16LengthForStore(p.Description) > utf16LengthForStore(description)) {
			fields = append(fields, "description=?", "complete=?")
			values = append(values, p.Description, p.Complete)
		}
		if salary == "" && p.Salary != "" {
			fields = append(fields, "salary=?")
			values = append(values, p.Salary)
			if p.Pay != nil {
				fields = append(fields, `"salaryMin"=?`, `"salaryMax"=?`, `"salaryCurrency"=?`, `"salaryPeriod"=?`)
				values = append(values, portalNullableInt(p.Pay.Min), portalNullableInt(p.Pay.Max), p.Pay.Currency, p.Pay.Period)
			}
		}
		if posted == nil && p.PostedAt != nil {
			fields = append(fields, `"postedAt"=?`)
			values = append(values, timestampArg(s.dialect, *p.PostedAt))
		}
		if remote == nil && p.Remote != nil {
			fields = append(fields, "remote=?")
			values = append(values, *p.Remote)
		}
	}
	if len(fields) == 0 {
		return nil
	}
	fields = append(fields, `"updatedAt"=?`)
	values = append(values, timestampArg(s.dialect, at), id)
	_, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Posting" SET `+strings.Join(fields, ",")+" WHERE id=?"), values...)
	return err
}
func utf16LengthForStore(value string) int { return len(utf16.Encode([]rune(value))) }
