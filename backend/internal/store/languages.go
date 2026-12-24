package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
	"unicode"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const maxLanguages = 1000

func (s *Store) ProfileLanguages(ctx context.Context, profile string) (domain.ProfileLanguages, error) {
	var list domain.ProfileLanguages
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		list, err = s.profileLanguages(ctx, tx, profile)
		return err
	})
	return list, err
}

func (s *Store) profileLanguages(ctx context.Context, tx *sql.Tx, profile string) (domain.ProfileLanguages, error) {
	list := domain.ProfileLanguages{ProfileID: profile}
	var exists string
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM "Profile" WHERE id=?`), profile).Scan(&exists); err != nil {
		return list, notFoundOrWrap("profile", err)
	}
	items, err := querySnapshotRows(ctx, s, tx, `SELECT id,name,level FROM "Language" ORDER BY sort,"createdAt",id LIMIT ?`, []any{maxLanguages + 1}, func(row rowScanner) (domain.Language, error) {
		var item domain.Language
		err := row.Scan(&item.ID, &item.Name, &item.Level)
		if err == nil && !domain.ValidLanguageLevel(item.Level) {
			return item, ErrConflict
		}
		return item, err
	})
	if err != nil {
		return list, err
	}
	if len(items) > maxLanguages {
		return list, ErrConflict
	}
	list.Items = items
	raw, err := json.Marshal([]any{"languages", profile, items})
	if err != nil {
		return list, err
	}
	list.Revision = auth.HashToken(string(raw))
	return list, nil
}

func (s *Store) ChangeLanguage(ctx context.Context, token, profile, key string, edit domain.LanguageEdit, now time.Time) (bool, error) {
	if !edit.ConfirmShared || strings.ContainsRune(edit.ID, 0) {
		return false, ErrValidation
	}
	switch edit.Action {
	case "ADD":
		// Match JavaScript trim, including the byte order mark and excluding NEL.
		edit.Name = strings.TrimFunc(edit.Name, func(r rune) bool { return r == '\ufeff' || r != '\u0085' && unicode.IsSpace(r) })
		if edit.ID != "" || edit.Name == "" || !validBasicText(edit.Name, 100) || !domain.ValidLanguageLevel(edit.Level) {
			return false, ErrValidation
		}
	case "LEVEL":
		if edit.ID == "" || edit.Name != "" || !domain.ValidLanguageLevel(edit.Level) {
			return false, ErrValidation
		}
	case "REMOVE":
		if edit.ID == "" || edit.Name != "" || edit.Level != "" {
			return false, ErrValidation
		}
	default:
		return false, ErrValidation
	}
	return s.applicationWrite(ctx, token, profile, "", key, "languages", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		list, err := s.profileLanguages(ctx, tx, profile)
		if err != nil {
			return err
		}
		if list.Revision != edit.Revision {
			return ErrConflict
		}
		var result sql.Result
		switch edit.Action {
		case "ADD":
			// Use the same CITEXT / NOCASE comparison as the web editor.
			result, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Language" SET level=? WHERE name=?`), edit.Level, edit.Name)
			if err != nil {
				return err
			}
			n, countErr := result.RowsAffected()
			if countErr != nil {
				return countErr
			}
			if n == 1 {
				return nil
			}
			if n != 0 || len(list.Items) >= maxLanguages {
				return ErrConflict
			}
			id, idErr := randomid.New("lang_")
			if idErr != nil {
				return idErr
			}
			result, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "Language" (id,name,level,sort,"createdAt")
				VALUES (?,?,?,(SELECT COALESCE(MAX(sort),-1)+1 FROM "Language"),?) ON CONFLICT DO NOTHING`), id, edit.Name, edit.Level, timestampArg(s.dialect, now))
		case "LEVEL":
			result, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Language" SET level=? WHERE id=?`), edit.Level, edit.ID)
		case "REMOVE":
			result, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM "Language" WHERE id=?`), edit.ID)
		}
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
	})
}
