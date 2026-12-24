package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

func offerDay(value nullTimestamp) *string {
	day := ""
	if value.Valid {
		day = value.Time.UTC().Format("2006-01-02")
	}
	return &day
}

func (s *Store) readOffer(ctx context.Context, tx *sql.Tx, a domain.Application, lock bool) (*domain.OfferView, error) {
	view := &domain.OfferView{PostedSalary: a.Salary}
	query := `SELECT id,salary,holidays,office,"startDate","decideBy","updatedAt" FROM "Offer" WHERE "applicationId"=?`
	if lock && s.dialect == DialectPostgres {
		query += ` FOR UPDATE`
	}
	var salary, holidays, office string
	var start, decision nullTimestamp
	var revision timestamp
	err := tx.QueryRowContext(ctx, s.rebind(query), a.ID).Scan(&view.ID, &salary, &holidays, &office, &start, &decision, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return view, nil
	}
	if err != nil {
		return nil, err
	}
	view.Terms = &domain.OfferTerms{Salary: &salary, Holidays: &holidays, Office: &office, StartDate: offerDay(start), DecideBy: offerDay(decision)}
	view.Revision = &revision.Time
	return view, nil
}

// Leave the posted salary, source email, application stage and drafts alone.
func (s *Store) saveOffer(ctx context.Context, tx *sql.Tx, a domain.Application, c domain.ActivityChange, now time.Time) error {
	if a.Status != domain.StatusOffer {
		return ErrConflict
	}
	current, err := s.readOffer(ctx, tx, a, true)
	if err != nil {
		return err
	}
	if current.ID != c.ID || (current.Revision == nil) != (c.ItemRevision == nil) || (current.Revision != nil && !current.Revision.Equal(*c.ItemRevision)) {
		return ErrConflict
	}
	t := c.Offer
	if t == nil || t.StartDate == nil || t.DecideBy == nil || t.Salary == nil || t.Holidays == nil || t.Office == nil {
		return ErrValidation
	}
	var dates [2]any
	for i, day := range []string{*t.StartDate, *t.DecideBy} {
		if day != "" {
			value, err := time.Parse("2006-01-02", day)
			if err != nil {
				return ErrValidation
			}
			dates[i] = timestampArg(s.dialect, value)
		}
	}
	if current.Revision != nil {
		if !now.Truncate(time.Millisecond).After(*current.Revision) {
			now = current.Revision.Add(time.Millisecond)
		}
		_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Offer" SET salary=?,holidays=?,office=?,"startDate"=?,"decideBy"=?,"updatedAt"=? WHERE id=? AND "applicationId"=?`), t.Salary, t.Holidays, t.Office, dates[0], dates[1], timestampArg(s.dialect, now), c.ID, a.ID)
		return err
	}
	id, err := randomid.New("offer_")
	if err != nil {
		return err
	}
	stamp := timestampArg(s.dialect, now)
	result, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "Offer" (id,"applicationId",salary,holidays,office,"startDate","decideBy","createdAt","updatedAt")
		VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT ("applicationId") DO NOTHING`), id, a.ID, t.Salary, t.Holidays, t.Office, dates[0], dates[1], stamp, stamp)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return ErrConflict
	}
	return err
}
