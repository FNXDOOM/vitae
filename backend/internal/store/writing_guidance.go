package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func guidanceOverride(raw json.RawMessage) (*domain.GuidanceOverride, error) {
	var fields domain.JSONObject
	var from int
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(fields["from"], &from) != nil || from < 1 {
		return nil, ErrConflict
	}
	text, ok := writingString(fields["text"])
	if !ok || !validBasicText(text, 4000) {
		return nil, ErrConflict
	}
	return &domain.GuidanceOverride{Text: text, From: from}, nil
}

func (s *Store) WritingGuidance(ctx context.Context, session, key string, catalog []domain.GuidanceItem, edit *domain.GuidanceEdit, now time.Time) (domain.WritingGuidance, bool, error) {
	var out domain.WritingGuidance
	var command any
	var target domain.GuidanceItem
	var text string
	if edit != nil {
		for _, item := range catalog {
			if item.Key == edit.Key {
				target = item
				break
			}
		}
		var ok bool
		text, ok = writingString(edit.Text)
		text = documentTrim(text)
		if !ok || !edit.Confirm || target.Key == "" || !validBasicText(text, 4000) {
			return out, false, ErrValidation
		}
		command = *edit
	}
	replay, err := s.browserSettingsTx(ctx, session, key, "writingGuidance", command, now, func(tx *sql.Tx) error {
		var raw string
		var stamp timestamp
		err := tx.QueryRowContext(ctx, `SELECT value,"updatedAt" FROM "Setting" WHERE "key"='guidance'`).Scan(&raw, &stamp)
		if errors.Is(err, sql.ErrNoRows) {
			raw = "{}"
		} else if err != nil {
			return err
		}
		var overrides domain.JSONObject
		if len(raw) > 1<<20 || json.Unmarshal([]byte(raw), &overrides) != nil {
			return ErrConflict
		}
		// Preserve unrecognized keys but never expose them to the editor.
		out.Items = slices.Clone(catalog)
		for i, item := range out.Items {
			if value, exists := overrides[item.Key]; exists {
				mine, err := guidanceOverride(value)
				if err != nil {
					return err
				}
				if documentTrim(mine.Text) != "" {
					out.Items[i].Mine = mine
				}
			}
		}
		binding, err := json.Marshal([]any{catalog, raw, stamp.Time.UTC()})
		if err != nil {
			return err
		}
		out.Revision = auth.HashToken("writingGuidance:" + string(binding))
		if edit == nil {
			return nil
		}
		if edit.Revision != out.Revision {
			return ErrConflict
		}
		if text == "" || text == documentTrim(target.Own) {
			if _, exists := overrides[target.Key]; !exists {
				return nil
			}
			delete(overrides, target.Key)
		} else {
			fields := domain.JSONObject{}
			if old, exists := overrides[target.Key]; exists && json.Unmarshal(old, &fields) != nil {
				return ErrConflict
			}
			fields["text"], err = json.Marshal(text)
			if err != nil {
				return err
			}
			fields["from"], err = json.Marshal(target.Version)
			if err != nil {
				return err
			}
			overrides[target.Key], err = json.Marshal(fields)
			if err != nil {
				return err
			}
		}
		updated, err := json.Marshal(overrides)
		if err != nil || len(updated) > 1<<20 {
			return ErrValidation
		}
		_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('guidance',?,?) ON CONFLICT ("key") DO UPDATE SET value=excluded.value,"updatedAt"=excluded."updatedAt"`), string(updated), timestampArg(s.dialect, now))
		return err
	})
	return out, replay, err
}
