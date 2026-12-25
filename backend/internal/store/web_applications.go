package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// RememberListView mirrors the web settings format, including the separate
// per-status list of columns shown as boards. The sort is shared by all views.
func (s *Store) RememberListView(ctx context.Context, view, ordering string, status *string, now time.Time) error {
	return s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		save := func(key, value string) error {
			_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "Setting" ("key",value,"updatedAt")
				VALUES (?,?,?) ON CONFLICT ("key") DO UPDATE SET value=excluded.value,"updatedAt"=excluded."updatedAt"`),
				key, value, timestampArg(s.dialect, now))
			return err
		}
		// Serialize the read/modify/write even when the status list has no row yet.
		if err := save("applicationsSort", ordering); err != nil {
			return err
		}
		if status == nil {
			return save("applicationsView", view)
		}
		var raw string
		err := tx.QueryRowContext(ctx, `SELECT value FROM "Setting" WHERE "key"='applicationsBoardStatuses'`).Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var previous []string
		if json.Unmarshal([]byte(raw), &previous) != nil {
			previous = nil
		}
		next := make([]string, 0, len(previous)+1)
		for _, item := range previous {
			if item != *status {
				next = append(next, item)
			}
		}
		if view == "board" {
			next = append(next, *status)
		}
		encoded, err := json.Marshal(next)
		if err != nil {
			return err
		}
		return save("applicationsBoardStatuses", string(encoded))
	})
}

// ReorderBoard mirrors board-order.ts across all profiles. Archived and
// filtered cards occupy slots too; drafts awaiting review have no slot.
func (s *Store) ReorderBoard(ctx context.Context, status domain.Status, ids []string) error {
	return s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		query := `SELECT id,"boardSort","updatedAt" FROM "Application" WHERE status=? AND "awaitingReview"=false`
		if s.dialect == DialectPostgres {
			query += ` FOR UPDATE`
		}
		rows, err := tx.QueryContext(ctx, s.rebind(query), status.String())
		if err != nil {
			return err
		}
		defer rows.Close()
		type card struct {
			id      string
			place   sql.NullInt64
			updated timestamp
		}
		var column []card
		present := make(map[string]bool)
		for rows.Next() {
			var c card
			if err := rows.Scan(&c.id, &c.place, &c.updated); err != nil {
				return err
			}
			column = append(column, c)
			present[c.id] = true
		}
		if err := rows.Err(); err != nil {
			return err
		}
		sort.SliceStable(column, func(i, j int) bool {
			a, b := column[i], column[j]
			if a.place.Valid != b.place.Valid {
				return !a.place.Valid
			}
			if !a.place.Valid {
				return a.updated.Time.After(b.updated.Time)
			}
			return a.place.Int64 < b.place.Int64
		})
		// Ignore duplicate IDs and cards that left the column before the request.
		var shown []string
		for _, id := range ids {
			if present[id] {
				shown = append(shown, id)
				present[id] = false
			}
		}
		for index, c := range column {
			id := c.id
			if !present[id] {
				id, shown = shown[0], shown[1:]
			}
			if id == c.id && c.place.Valid && c.place.Int64 == int64(index) {
				continue
			}
			// A reorder never advances updatedAt or the application revision.
			result, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET "boardSort"=?
				WHERE id=? AND status=? AND "awaitingReview"=false`), index, id, status.String())
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil {
				return err
			} else if n != 1 {
				return ErrConflict
			}
		}
		return nil
	})
}
