package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

var basicTextLimits = map[string]int{
	"name": 200, "headline": 300, "summary": 5000, "email": 320, "phone": 60,
	"dob": 10, "address": 300, "city": 120, "country": 120,
}

func (s *Store) ProfileBasics(ctx context.Context, profile string) (domain.ProfileBasics, error) {
	var result domain.ProfileBasics
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.profileBasics(ctx, tx, profile)
		return err
	})
	return result, err
}

func (s *Store) profileBasics(ctx context.Context, tx *sql.Tx, profile string) (domain.ProfileBasics, error) {
	result := domain.ProfileBasics{ProfileID: profile}
	var headline, summary string
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT headline,summary FROM "Profile" WHERE id=?`), profile).Scan(&headline, &summary); err != nil {
		return result, notFoundOrWrap("profile", err)
	}
	fields, err := s.loadSnapshotProfileFieldsTx(ctx, tx)
	if err != nil {
		return result, err
	}
	result.Basics, err = json.Marshal(snapshotBasicsFromFields(fields, headline, summary))
	if err != nil {
		return result, err
	}
	// Bind the stored links too: normalized labels can hide edits to legacy rows.
	raw, err := json.Marshal([]any{profile, result.Basics, fields["links"], fields["website"], fields["linkedin"]})
	if err != nil {
		return result, err
	}
	result.Revision = auth.HashToken(string(raw))
	return result, nil
}

func validBasicText(text string, limit int) bool {
	return !strings.ContainsRune(text, 0) && len(utf16.Encode([]rune(text))) <= limit
}

// Map only explicitly submitted keys to storage. Empty values remove shared rows.
func basicsValues(edit domain.BasicsEdit) (map[string]string, error) {
	if len(edit.Changes) == 0 {
		return nil, ErrValidation
	}
	values := make(map[string]string)
	for key, raw := range edit.Changes {
		if snapshotRawNull(raw) || (!edit.ConfirmShared && key != "headline" && key != "summary") {
			return nil, ErrValidation
		}
		switch key {
		case "showAge":
			var show bool
			if json.Unmarshal(raw, &show) != nil {
				return nil, ErrValidation
			}
			values[key] = ""
			if show {
				values[key] = "true"
			}
		case "links":
			var input []map[string]*string
			if json.Unmarshal(raw, &input) != nil || len(input) > 8 {
				return nil, ErrValidation
			}
			for _, link := range input {
				if len(link) != 2 || link["label"] == nil || link["url"] == nil || !validBasicText(*link["label"], 40) || !validBasicText(*link["url"], 500) {
					return nil, ErrValidation
				}
			}
			links := snapshotLinksFromJSON(map[string]json.RawMessage{"links": raw})
			values["website"], values["linkedin"], values["links"] = "", "", ""
			if len(links) > 0 {
				encoded, err := json.Marshal(links)
				if err != nil {
					return nil, err
				}
				values["links"] = string(encoded)
			}
		default:
			limit, ok := basicTextLimits[key]
			var value string
			if !ok || json.Unmarshal(raw, &value) != nil || !validBasicText(value, limit) {
				return nil, ErrValidation
			}
			if key == "dob" && value != "" {
				if _, err := time.Parse(time.DateOnly, value); err != nil {
					return nil, ErrValidation
				}
			}
			values[key] = value
		}
	}
	return values, nil
}

func (s *Store) ChangeProfileBasics(ctx context.Context, token, profile, key string, edit domain.BasicsEdit, now time.Time) (bool, error) {
	values, err := basicsValues(edit)
	if err != nil {
		return false, err
	}
	return s.applicationWrite(ctx, token, profile, "", key, "basics", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		current, err := s.profileBasics(ctx, tx, profile)
		if err != nil {
			return err
		}
		if current.Revision != edit.Revision {
			return ErrConflict
		}
		stamp := timestampArg(s.dialect, now)
		for field, value := range values {
			switch {
			case field == "headline":
				_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Profile" SET headline=?,"updatedAt"=? WHERE id=?`), value, stamp, profile)
			case field == "summary":
				_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Profile" SET summary=?,"updatedAt"=? WHERE id=?`), value, stamp, profile)
			case value == "":
				_, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM "ProfileField" WHERE "key"=?`), field)
			default:
				_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "ProfileField" ("key",value,"updatedAt") VALUES (?,?,?)
					ON CONFLICT ("key") DO UPDATE SET value=excluded.value,"updatedAt"=excluded."updatedAt"`), field, value, stamp)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
}
