package store

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// The web editor and sent snapshots break sort ties by creation time.
// ID makes the cursor deterministic even for entries created together.
const resumeEntryOrder = `sort,"createdAt",id`

type resumeList struct {
	table         string
	columns       []string
	certification bool
}

func resumeListFor(kind domain.EntryKind) (resumeList, error) {
	common := []string{`link`, `"onResumes"`}
	switch kind {
	case domain.Certifications:
		return resumeList{
			table: `"Certification"`, certification: true,
			columns: append(common, `name`, `issuer`, `"credentialId"`, `"year"`, `"month"`, `"expiryYear"`, `"expiryMonth"`),
		}, nil
	case domain.Publications:
		return resumeList{table: `"Publication"`, columns: append(common, `citation`)}, nil
	default:
		return resumeList{}, ErrValidation
	}
}

func (list resumeList) query() string {
	return `SELECT id,"updatedAt",` + strings.Join(list.columns, ",") + ` FROM ` + list.table + ` WHERE "profileId"=?`
}

func (list resumeList) blank(id string) domain.ResumeEntry {
	item := domain.ResumeEntry{ID: id, OnResumes: true}
	if list.certification {
		item.CertificationFields = &domain.CertificationFields{}
	} else {
		item.PublicationFields = &domain.PublicationFields{}
	}
	return item
}

func (list resumeList) scan(row rowScanner) (domain.ResumeEntry, error) {
	item := list.blank("")
	var rev timestamp
	fields := []any{&item.ID, &rev, &item.Link, &item.OnResumes}
	if list.certification {
		fields = append(fields, &item.Name, &item.Issuer, &item.CredentialID, &item.Year, &item.Month, &item.ExpiryYear, &item.ExpiryMonth)
	} else {
		fields = append(fields, &item.Citation)
	}
	err := row.Scan(fields...)
	item.Revision = rev.Time.UTC()
	return item, err
}

func resumeValues(item domain.ResumeEntry) []any {
	values := []any{item.Link, item.OnResumes}
	if item.CertificationFields != nil {
		return append(values, item.Name, item.Issuer, item.CredentialID, item.Year, item.Month, item.ExpiryYear, item.ExpiryMonth)
	}
	return append(values, item.Citation)
}

func (list resumeList) valid(item *domain.ResumeEntry) bool {
	if item == nil || item.ID == "" || item.Revision.IsZero() || !validBasicText(item.Link, 500) {
		return false
	}
	if !list.certification {
		return item.CertificationFields == nil && item.PublicationFields != nil && validBasicText(item.Citation, 3000)
	}
	if item.CertificationFields == nil || item.PublicationFields != nil {
		return false
	}
	year := func(n *int) bool { return n == nil || *n >= 1900 && *n <= 2100 }
	month := func(n *int) bool { return n == nil || *n >= 1 && *n <= 12 }
	dates := year(item.Year) && year(item.ExpiryYear) && month(item.Month) && month(item.ExpiryMonth)
	return dates && validBasicText(item.Name, 300) && validBasicText(item.Issuer, 200) && validBasicText(item.CredentialID, 200)
}

func (s *Store) ResumeEntries(ctx context.Context, kind domain.EntryKind, profile, after string) (domain.ResumeEntryPage, error) {
	list, err := resumeListFor(kind)
	if err != nil {
		return domain.ResumeEntryPage{}, err
	}
	return orderedEntryPage(ctx, s, profile, after, list.table, list.query(), list.scan, func(item domain.ResumeEntry) string { return item.ID })
}

// Only pass store-defined table names and profile-scoped queries. Resolve
// the cursor and load its page in the same database snapshot.
func orderedEntryPage[T any](ctx context.Context, s *Store, profile, after, table, baseQuery string,
	scan func(rowScanner) (T, error), idOf func(T) string,
) (domain.OrderedEntryPage[T], error) {
	const size = 25
	var page domain.OrderedEntryPage[T]
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		page = domain.OrderedEntryPage[T]{ProfileID: profile}
		var id string
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM "Profile" WHERE id=?`), profile).Scan(&id); err != nil {
			return notFoundOrWrap("profile", err)
		}
		query := baseQuery
		args := []any{profile}
		if after != "" {
			cursor := ` FROM ` + table + entryScope
			err := tx.QueryRowContext(ctx, s.rebind(`SELECT id`+cursor), profile, after).Scan(&id)
			if errors.Is(err, sql.ErrNoRows) {
				return ErrConflict
			}
			if err != nil {
				return err
			}
			// Keep the DB's native timestamp representation in the comparison.
			query += ` AND (` + resumeEntryOrder + `) > (SELECT ` + resumeEntryOrder + cursor + `)`
			args = append(args, profile, after)
		}
		query += ` ORDER BY ` + resumeEntryOrder + ` LIMIT ?`
		items, err := querySnapshotRows(ctx, s, tx, query, append(args, size+1), scan)
		if err != nil {
			return err
		}
		if len(items) > size {
			next := idOf(items[size-1])
			page.NextCursor = &next
			items = items[:size]
		}
		page.Items = items
		return nil
	})
	return page, err
}

func (s *Store) ChangeResumeEntry(ctx context.Context, w domain.ResumeEntryWrite) (string, bool, error) {
	list, err := resumeListFor(w.Kind)
	if err != nil {
		return "", false, err
	}
	c := w.Command
	namespace := string(w.Kind)
	var created string
	switch c.Action {
	case "CREATE":
		created = namespace + "_" + auth.HashToken(namespace+"-id\n"+w.Token+"\n"+w.Key)
	case "REORDER":
		if c.PreviousIDs == nil || c.IDs == nil {
			return "", false, ErrValidation
		}
	case "SAVE", "REMOVE", "RESTORE":
		if !list.valid(c.Entry) {
			return "", false, ErrValidation
		}
		if c.Action == "RESTORE" {
			namespace += "Restore"
		}
	default:
		return "", false, ErrValidation
	}
	apply := func(tx *sql.Tx, _ domain.Application) error {
		switch c.Action {
		case "CREATE":
			return s.insertResumeEntry(ctx, tx, list, w, list.blank(created))
		case "REORDER":
			return s.reorderResumeEntries(ctx, tx, list, w)
		case "RESTORE":
			removal := c
			removal.Action = "REMOVE"
			if err := s.requireRemoval(ctx, tx, w.Token, w.Profile, w.Key, string(w.Kind), removal); err != nil {
				return err
			}
			return s.insertResumeEntry(ctx, tx, list, w, *c.Entry)
		}
		item := *c.Entry
		current, err := list.scan(tx.QueryRowContext(ctx, s.rebind(list.query()+` AND id=?`), w.Profile, item.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if !current.Revision.Equal(item.Revision) {
			return ErrConflict
		}
		if c.Action == "REMOVE" {
			if !reflect.DeepEqual(current, item) {
				return ErrConflict
			}
			_, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM `+list.table+entryScope), w.Profile, item.ID)
			return err
		}
		stamp := timestampArg(s.dialect, nextEntryRevision(w.Now, item.Revision))
		query := `UPDATE ` + list.table + ` SET ` + strings.Join(list.columns, `=?,`) + `=?,"updatedAt"=?` + entryScope
		_, err = tx.ExecContext(ctx, s.rebind(query), append(resumeValues(item), stamp, w.Profile, item.ID)...)
		return err
	}
	replay, err := s.applicationWrite(ctx, w.Token, w.Profile, "", w.Key, namespace, c, time.Time{}, w.Now, apply)
	return created, replay, err
}

func (s *Store) insertResumeEntry(
	ctx context.Context, tx *sql.Tx, list resumeList, w domain.ResumeEntryWrite, item domain.ResumeEntry,
) error {
	var first, last int64
	bounds := `SELECT COALESCE(MIN(sort),1),COALESCE(MAX(sort),-1) FROM ` + list.table + ` WHERE "profileId"=?`
	if err := tx.QueryRowContext(ctx, s.rebind(bounds), w.Profile).Scan(&first, &last); err != nil {
		return err
	}
	rank := first - 1
	if w.Command.Action == "RESTORE" {
		rank = last + 1
	}
	if rank < -2147483648 || rank > 2147483647 {
		return ErrConflict
	}
	query := `INSERT INTO ` + list.table + ` (` + strings.Join(list.columns, ",") + `,id,"profileId",sort,"createdAt","updatedAt")
		VALUES (` + strings.Repeat("?,", len(list.columns)) + `?,?,?,?,?) ON CONFLICT DO NOTHING`
	values := append(resumeValues(item), item.ID, w.Profile, rank,
		timestampArg(s.dialect, w.Now), timestampArg(s.dialect, nextEntryRevision(w.Now, item.Revision)))
	return checkProfileInsert(tx.ExecContext(ctx, s.rebind(query), values...))
}

func checkProfileInsert(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) reorderResumeEntries(ctx context.Context, tx *sql.Tx, list resumeList, w domain.ResumeEntryWrite) error {
	c := w.Command
	if len(c.PreviousIDs) != len(c.IDs) {
		return ErrConflict
	}
	type entryClock struct {
		id       string
		revision timestamp
	}
	query := `SELECT id,"updatedAt" FROM ` + list.table + ` WHERE "profileId"=? ORDER BY ` + resumeEntryOrder + ` LIMIT ?`
	entries, err := querySnapshotRows(ctx, s, tx, query, []any{w.Profile, len(c.IDs) + 1}, func(row rowScanner) (entryClock, error) {
		var entry entryClock
		err := row.Scan(&entry.id, &entry.revision)
		return entry, err
	})
	if err != nil {
		return err
	}
	if len(entries) != len(c.IDs) {
		return ErrConflict
	}
	// Validate the entire observed order and the permutation before writing.
	byID := make(map[string]time.Time, len(entries))
	for i, entry := range entries {
		if entry.id != c.PreviousIDs[i] {
			return ErrConflict
		}
		byID[entry.id] = entry.revision.Time
	}
	return s.saveEntryRanks(ctx, tx, list.table, w.Profile, c.IDs, byID, w.Now)
}

// Check the complete permutation before touching ranks. Table names come
// only from store-defined section descriptors.
func (s *Store) saveEntryRanks(ctx context.Context, tx *sql.Tx, table, profile string, ids []string, byID map[string]time.Time, now time.Time) error {
	if len(ids) != len(byID) {
		return ErrConflict
	}
	revisions := make([]time.Time, len(ids))
	for i, id := range ids {
		previous, ok := byID[id]
		if !ok {
			return ErrConflict
		}
		revisions[i] = nextEntryRevision(now, previous)
		delete(byID, id)
	}
	update := s.rebind(`UPDATE ` + table + ` SET sort=?,"updatedAt"=?` + entryScope)
	for i, id := range ids {
		if err := checkProfileInsert(tx.ExecContext(ctx, update, i, timestampArg(s.dialect, revisions[i]), profile, id)); err != nil {
			return err
		}
	}
	return nil
}
