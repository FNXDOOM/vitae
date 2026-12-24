package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// Project the saved web match as a whole. Never turn an invalid or truncated
// match into a different coverage score, or send profile IDs to the client.
func projectMatch(raw string) []domain.MatchItem {
	return projectSavedMatch(raw, nil)
}

func projectSavedMatch(raw string, legacy []string) []domain.MatchItem {
	var saved struct {
		Items []map[string]any `json:"items"`
	}
	if json.Unmarshal([]byte(raw), &saved) != nil || len(saved.Items) > 100 {
		return nil
	}
	items := make([]domain.MatchItem, 0, len(saved.Items))
	for i, row := range saved.Items {
		requirement, _ := row["requirement"].(string)
		result, _ := row["result"].(string)
		if requirement == "" || strings.TrimSpace(requirement) != requirement || strings.ContainsRune(requirement, 0) || len(utf16.Encode([]rune(requirement))) > 2000 {
			return nil
		}
		if result != "gap" && result != "covered" && result != "partial" {
			return nil
		}
		roles, ok := row["experienceIds"].([]any)
		if !ok {
			return nil
		}
		for _, role := range roles {
			if _, ok := role.(string); !ok {
				return nil
			}
		}
		for _, key := range []string{"skill", "note", "addable"} {
			value, present := row[key]
			if !present && key != "addable" {
				return nil
			}
			if _, ok := value.(string); !ok && value != nil {
				return nil
			}
		}
		item := domain.MatchItem{Requirement: requirement, Result: result}
		suggestion, present := row["addable"]
		// Explicit null is an engine decision. Only legacy rows omit the field.
		if !present && i < len(legacy) {
			suggestion = legacy[i]
		}
		if name, ok := suggestion.(string); ok && result == "gap" && !strings.ContainsAny(name, "\x00\r\n") && len(utf16.Encode([]rune(name))) <= 200 {
			item.Addable = strings.TrimSpace(name)
		}
		if value, present := row["mustHave"]; present {
			must, ok := value.(bool)
			if !ok {
				return nil
			}
			item.MustHave = &must
		}
		if note, ok := row["note"].(string); ok && result != "gap" && len(utf16.Encode([]rune(note))) <= 2000 {
			item.Note = note
		}
		items = append(items, item)
	}
	return items
}

func (s *Store) activityMatch(ctx context.Context, tx *sql.Tx, app string) ([]domain.MatchItem, error) {
	var raw, extracted sql.NullString
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT substr(CAST("match" AS TEXT),1,524289),substr(CAST("extracted" AS TEXT),1,524289) FROM "Application" WHERE id=?`), app).Scan(&raw, &extracted)
	if err != nil || !raw.Valid || len(raw.String) > 524288 {
		return nil, err
	}
	items := projectSavedMatch(raw.String, legacySkills(extracted.String))
	if len(items) == 0 {
		return nil, nil
	}
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT id,requirement FROM "KnownGap" WHERE "applicationId"=?`), app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, requirement string
		if err := rows.Scan(&id, &requirement); err != nil {
			return nil, err
		}
		for i, item := range items {
			if item.Result == "gap" && item.Requirement == requirement {
				items[i].KnownGapID = id
			}
		}
	}
	return items, rows.Err()
}

// The caller holds the application lock and commits the receipt alongside
// this change. Undo names the specific row, so it cannot erase a newer mark.
func (s *Store) changeKnownGap(ctx context.Context, tx *sql.Tx, app string, c domain.ActivityChange, now time.Time) error {
	items, err := s.activityMatch(ctx, tx, app)
	if err != nil {
		return err
	}
	found := false
	for _, item := range items {
		if item.Requirement == c.Text {
			if item.Result != "gap" || item.KnownGapID != c.ID {
				return ErrConflict
			}
			found = true
		}
	}
	if !found {
		return ErrConflict
	}
	var result sql.Result
	if c.Kind == "MARK_GAP" {
		id, e := randomid.New("gap_")
		if e != nil {
			return e
		}
		result, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "KnownGap" (id,"applicationId",requirement,"createdAt") VALUES (?,?,?,?) ON CONFLICT ("applicationId",requirement) DO NOTHING`), id, app, c.Text, timestampArg(s.dialect, now))
	} else {
		result, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM "KnownGap" WHERE id=? AND "applicationId"=? AND requirement=?`), c.ID, app, c.Text)
	}
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err == nil && count != 1 {
		return ErrConflict
	}
	return err
}
