package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"sort"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func orderedSection(kind domain.EntryKind) (entrySection, error) {
	if kind == domain.Roles {
		return entrySection{table: `"Experience"`, order: "experienceOrder"}, nil
	}
	return sectionFor(kind)
}

type entryOrderState struct {
	domain.EntryOrder
	profilePreferences
}

type profilePreferences struct {
	settings map[string]json.RawMessage
	updated  timestamp
}

func (s *Store) profilePreferences(ctx context.Context, tx *sql.Tx, profile string) (profilePreferences, error) {
	var state profilePreferences
	var settings jsonColumn
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT settings,"updatedAt" FROM "Profile" WHERE id=?`), profile).Scan(&settings, &state.updated); err != nil {
		return state, notFoundOrWrap("profile", err)
	}
	if settings.Valid && json.Unmarshal(settings.Raw, &state.settings) != nil {
		return state, ErrConflict
	}
	if state.settings == nil {
		state.settings = make(map[string]json.RawMessage)
	}
	return state, nil
}

func (s *Store) savePreferences(ctx context.Context, tx *sql.Tx, profile string, state profilePreferences, now time.Time) error {
	settings, err := json.Marshal(state.settings)
	if err != nil {
		return err
	}
	query := `UPDATE "Profile" SET settings=` + s.jsonPlaceholder() + `,"updatedAt"=? WHERE id=?`
	return checkProfileInsert(tx.ExecContext(ctx, s.rebind(query), string(settings), timestampArg(s.dialect, nextEntryRevision(now, state.updated.Time)), profile))
}

func (s *Store) loadEntryOrder(ctx context.Context, tx *sql.Tx, profile string, kind domain.EntryKind, section entrySection) (entryOrderState, error) {
	prefs, err := s.profilePreferences(ctx, tx, profile)
	state := entryOrderState{profilePreferences: prefs}
	if err != nil {
		return state, err
	}
	state.ProfileID, state.Section = profile, kind
	if json.Unmarshal(state.settings[section.order], &state.Order) != nil || state.Order != "manual" {
		state.Order = "date"
	}
	type rowState struct {
		domain.EntryClock
		Rank  int
		Start snapshotDateSpan
	}
	query := `SELECT id,"updatedAt",sort,"startYear","startMonth" FROM ` + section.table + ` WHERE "profileId"=? ORDER BY id LIMIT ?`
	rows, err := querySnapshotRows(ctx, s, tx, query, []any{profile, domain.MaxOrderedEntries + 1}, func(row rowScanner) (rowState, error) {
		var item rowState
		var updated timestamp
		var year, month sql.NullInt64
		err := row.Scan(&item.ID, &updated, &item.Rank, &year, &month)
		item.Revision = updated.Time.UTC()
		item.Start.StartYear, item.Start.StartMonth = snapshotNumber(year), snapshotNumber(month)
		return item, err
	})
	if err != nil {
		return state, err
	}
	if len(rows) > domain.MaxOrderedEntries {
		return state, ErrConflict
	}
	// Use the first-send date comparison. Equal dates and ranks retain
	// deterministic ID order from the query.
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		return snapshotEntryLess(a.Start, b.Start, a.Rank, b.Rank, state.Order)
	})
	state.Items = make([]domain.EntryClock, len(rows))
	for i, row := range rows {
		state.Items[i] = row.EntryClock
	}
	// Include ranks even in date mode: a browser reorder may change tie
	// breakers without changing the currently visible sequence.
	payload, err := json.Marshal([]any{profile, kind, state.Order, rows})
	if err != nil {
		return state, err
	}
	state.Revision = auth.HashToken("entry-order:" + string(payload))
	return state, nil
}

func (s *Store) ProfileEntryOrder(ctx context.Context, profile string, kind domain.EntryKind) (domain.EntryOrder, error) {
	section, err := orderedSection(kind)
	if err != nil {
		return domain.EntryOrder{}, err
	}
	var state entryOrderState
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		state, err = s.loadEntryOrder(ctx, tx, profile, kind, section)
		return err
	})
	return state.EntryOrder, err
}

func (s *Store) ChangeEntryOrder(ctx context.Context, token, profile, key string, edit domain.EntryOrderEdit, now time.Time) (bool, error) {
	section, err := orderedSection(edit.Section)
	if err != nil {
		return false, err
	}
	if (edit.Order != "manual" && edit.Order != "date") || (edit.Order == "manual") != (edit.IDs != nil) || len(edit.IDs) > domain.MaxOrderedEntries {
		return false, ErrValidation
	}
	return s.applicationWrite(ctx, token, profile, "", key, "entryOrder", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		state, err := s.loadEntryOrder(ctx, tx, profile, edit.Section, section)
		if err != nil {
			return err
		}
		if state.Revision != edit.Revision {
			return ErrConflict
		}
		if edit.Order == "manual" {
			byID := make(map[string]time.Time, len(state.Items))
			for _, item := range state.Items {
				byID[item.ID] = item.Revision
			}
			if err := s.saveEntryRanks(ctx, tx, section.table, profile, edit.IDs, byID, now); err != nil {
				return err
			}
		}
		// Returning to date order only changes the preference. Preserve
		// every stored rank, linked skill and unrelated profile setting.
		state.settings[section.order], err = json.Marshal(edit.Order)
		if err != nil {
			return err
		}
		return s.savePreferences(ctx, tx, profile, state.profilePreferences, now)
	})
}
