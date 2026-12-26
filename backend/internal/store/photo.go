package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"image/jpeg"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (s *Store) profilePhoto(ctx context.Context, tx *sql.Tx, profile string) (domain.ProfilePhoto, error) {
	result := domain.ProfilePhoto{ProfileID: profile}
	var visibility string
	err := tx.QueryRowContext(ctx, s.rebind(`SELECT
		COALESCE((SELECT value FROM "ProfileField" WHERE "key"='photo'),''),
		COALESCE((SELECT value FROM "ProfileField" WHERE "key"='photoOnResumes'),'')
		FROM "Profile" WHERE id=?`), profile).Scan(&result.Src, &visibility)
	if err != nil {
		return result, notFoundOrWrap("profile", err)
	}
	raw, err := json.Marshal([]string{profile, result.Src, visibility})
	if err != nil {
		return result, err
	}
	result.Revision = auth.HashToken(string(raw))
	if !validResumePhoto(result.Src) {
		result.Src = ""
	}
	result.OnResumes = visibility != "false"
	return result, nil
}

func (s *Store) ProfilePhoto(ctx context.Context, profile string) (domain.ProfilePhoto, error) {
	var result domain.ProfilePhoto
	err := s.inTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.profilePhoto(ctx, tx, profile)
		return err
	})
	return result, err
}

// Existing web photos can use older dimensions and formats. Only new mobile
// uploads must be cropped. Check dimensions before allocating decoded pixels.
func validMobileCrop(src string) bool {
	payload, ok := strings.CutPrefix(src, "data:image/jpeg;base64,")
	if !ok || !validResumePhoto(src) {
		return false
	}
	data, err := base64.StdEncoding.Strict().DecodeString(payload)
	if err != nil {
		return false
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width != 720 || cfg.Height != 960 {
		return false
	}
	_, err = jpeg.Decode(bytes.NewReader(data))
	return err == nil
}

func (s *Store) ChangeProfilePhoto(ctx context.Context, token, profile, key string, edit domain.PhotoEdit, now time.Time) (bool, error) {
	if !edit.ConfirmShared || (edit.Action == "RESTORE") != (edit.RemovalKey != "") {
		return false, ErrValidation
	}
	switch edit.Action {
	case "SAVE":
		if edit.Src == nil || edit.OnResumes == nil || !validMobileCrop(*edit.Src) {
			return false, ErrValidation
		}
	case "RESTORE":
		if edit.Src == nil || edit.OnResumes == nil || *edit.Src == "" || !validResumePhoto(*edit.Src) {
			return false, ErrValidation
		}
	case "VISIBILITY":
		if edit.Src != nil || edit.OnResumes == nil {
			return false, ErrValidation
		}
	case "REMOVE":
		if edit.Src != nil || edit.OnResumes != nil {
			return false, ErrValidation
		}
	default:
		return false, ErrValidation
	}
	return s.applicationWrite(ctx, token, profile, "", key, "photo", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		current, err := s.profilePhoto(ctx, tx, profile)
		if err != nil {
			return err
		}
		if current.Revision != edit.Revision || (edit.Action == "VISIBILITY" || edit.Action == "REMOVE") && current.Src == "" {
			return ErrConflict
		}
		// A legacy picture may bypass the crop rule only if its exact bytes and
		// visibility are bound to this device's unconsumed removal receipt.
		digest := func(source string, visible bool) string {
			raw, _ := json.Marshal([]any{profile, source, visible})
			return "photo:" + auth.HashToken(string(raw))
		}
		if edit.Action == "REMOVE" {
			binding, _, err := writeReceipt(token, profile, "", key, "photo", nil)
			if err != nil {
				return err
			}
			if err = checkProfileInsert(tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRequest" SET "resourceId"=? WHERE "key"=? AND "tokenId"=?`), digest(current.Src, current.OnResumes), binding, token)); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `DELETE FROM "ProfileField" WHERE "key" IN ('photo','photoOnResumes')`)
			return err
		}
		if edit.Action == "RESTORE" {
			var count int
			if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM "ProfileField" WHERE "key" IN ('photo','photoOnResumes')`).Scan(&count); err != nil {
				return err
			}
			if count != 0 {
				return ErrConflict
			}
			binding, _, err := writeReceipt(token, profile, "", edit.RemovalKey, "photo", nil)
			if err != nil {
				return err
			}
			if err = checkProfileInsert(tx.ExecContext(ctx, s.rebind(`UPDATE "MobileRequest" SET "resourceId"='undone' WHERE "key"=? AND "tokenId"=? AND "resourceId"=?`), binding, token, digest(*edit.Src, *edit.OnResumes))); err != nil {
				return err
			}
		}
		upsert := func(field, value string) error {
			_, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "ProfileField" ("key",value,"updatedAt") VALUES (?,?,?)
				ON CONFLICT ("key") DO UPDATE SET value=excluded.value,"updatedAt"=excluded."updatedAt"`), field, value, timestampArg(s.dialect, now))
			return err
		}
		if edit.Src != nil {
			if err := upsert("photo", *edit.Src); err != nil {
				return err
			}
		}
		if !*edit.OnResumes {
			return upsert("photoOnResumes", "false")
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM "ProfileField" WHERE "key"='photoOnResumes'`)
		return err
	})
}
