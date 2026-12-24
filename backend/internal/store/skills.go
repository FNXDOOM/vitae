package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const maxProfileSkills = 1000

func (s *Store) ProfileSkills(ctx context.Context, profile string) (domain.ProfileSkills, error) {
	var result skillSnapshot
	err := s.inTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		result, err = s.profileSkills(ctx, tx, profile)
		return err
	})
	return result.ProfileSkills, err
}

type skillSnapshot struct {
	domain.ProfileSkills
	ids []string
}

func (s *Store) profileSkills(ctx context.Context, tx *sql.Tx, profile string) (skillSnapshot, error) {
	result := skillSnapshot{ProfileSkills: domain.ProfileSkills{ProfileID: profile, Items: []domain.ProfileSkill{}}}
	var exists string
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM "Profile" WHERE id=?`), profile).Scan(&exists); err != nil {
		return result, notFoundOrWrap("profile", err)
	}
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT id,name,"group" FROM "Skill" WHERE "profileId"=? ORDER BY sort,"createdAt",id LIMIT ?`), profile, maxProfileSkills+1)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		if len(ids) == maxProfileSkills {
			return result, ErrConflict
		}
		var id string
		var item domain.ProfileSkill
		if err := rows.Scan(&id, &item.Name, &item.Group); err != nil {
			return result, err
		}
		ids = append(ids, id)
		result.Items = append(result.Items, item)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	// Include identities so removing and recreating a skill invalidates old edits.
	raw, err := json.Marshal([]any{profile, ids, result.Items})
	if err != nil {
		return result, err
	}
	result.Revision = auth.HashToken(string(raw))
	result.ids = ids
	return result, nil
}

type orderSnapshot struct {
	domain.SkillOrder
	ids      []string
	settings map[string]json.RawMessage
}

func (s *Store) skillOrder(ctx context.Context, tx *sql.Tx, profile string) (orderSnapshot, error) {
	var state orderSnapshot
	list, err := s.profileSkills(ctx, tx, profile)
	if err != nil {
		return state, err
	}
	state.ProfileSkills, state.ids = list.ProfileSkills, list.ids
	var stored jsonColumn
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT settings FROM "Profile" WHERE id=?`), profile).Scan(&stored); err != nil {
		return state, err
	}
	if stored.Valid && json.Unmarshal(stored.Raw, &state.settings) != nil {
		return state, ErrConflict
	}
	if state.settings == nil {
		state.settings = make(map[string]json.RawMessage)
	}
	if json.Unmarshal(state.settings["skillOrder"], &state.Order) != nil || state.Order != "manual" {
		state.Order = "relevance"
	}
	// Indices are meaningful only for this exact profile, sequence and preference.
	state.Revision = auth.HashToken("skill-order:" + list.Revision + ":" + state.Order)
	return state, nil
}

func (s *Store) ProfileSkillOrder(ctx context.Context, profile string) (domain.SkillOrder, error) {
	var state orderSnapshot
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		state, err = s.skillOrder(ctx, tx, profile)
		return err
	})
	return state.SkillOrder, err
}

func (s *Store) ChangeSkillOrder(ctx context.Context, token, profile, key string, edit domain.SkillOrderEdit, now time.Time) (bool, error) {
	if edit.Order != "manual" && edit.Order != "relevance" || edit.Positions != nil && (edit.Order != "manual" || len(edit.Positions) == 0) {
		return false, ErrValidation
	}
	// Share the skills lock and device receipt namespace with membership edits.
	return s.applicationWrite(ctx, token, profile, "", key, "skills", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		current, err := s.skillOrder(ctx, tx, profile)
		if err != nil {
			return err
		}
		if current.Revision != edit.Revision {
			return ErrConflict
		}
		if edit.Positions != nil {
			if len(edit.Positions) != len(current.ids) {
				return ErrValidation
			}
			seen := make([]bool, len(current.ids))
			var query strings.Builder
			query.WriteString(`UPDATE "Skill" SET sort=CASE id`)
			args := make([]any, 0, len(current.ids)+1)
			for rank, index := range edit.Positions {
				if index < 0 || index >= len(seen) || seen[index] {
					return ErrValidation
				}
				seen[index] = true
				// Only server-generated integer ranks enter SQL; all IDs are bound.
				query.WriteString(" WHEN ? THEN " + strconv.Itoa(rank))
				args = append(args, current.ids[index])
			}
			query.WriteString(` ELSE sort END WHERE "profileId"=?`)
			result, err := tx.ExecContext(ctx, s.rebind(query.String()), append(args, profile)...)
			if err != nil {
				return err
			}
			if n, err := result.RowsAffected(); err != nil {
				return err
			} else if n != int64(len(current.ids)) {
				return ErrConflict
			}
		}
		current.settings["skillOrder"] = json.RawMessage(strconv.Quote(edit.Order))
		settings, err := json.Marshal(current.settings)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Profile" SET settings=`+s.jsonPlaceholder()+`,"updatedAt"=? WHERE id=?`), string(settings), timestampArg(s.dialect, now), profile)
		return err
	})
}

func (s *Store) ChangeProfileSkill(ctx context.Context, token, profile, key string, edit domain.SkillEdit, now time.Time) (bool, error) {
	if edit.Action != "RENAME_GROUP" && (edit.Name == nil || *edit.Name == "") {
		return false, ErrValidation
	}
	return s.applicationWrite(ctx, token, profile, "", key, "skills", edit, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		current, err := s.profileSkills(ctx, tx, profile)
		if err != nil {
			return err
		}
		if current.Revision != edit.Revision {
			return ErrConflict
		}
		var result sql.Result
		var expected int64 = 1
		switch edit.Action {
		case "ADD":
			if edit.Group == nil {
				return ErrValidation
			}
			// Match the web editor's findOrCreateSkill, including the database's
			// case-insensitive comparison. Keep links, spelling and sort intact.
			result, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Skill" SET "group"=? WHERE "profileId"=? AND name=?`), *edit.Group, profile, edit.Name)
			if err != nil {
				return err
			}
			updated, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if updated == 1 {
				return nil
			}
			if updated != 0 || len(current.Items) >= maxProfileSkills {
				return ErrConflict
			}
			id, errID := randomid.New("skill_")
			if errID != nil {
				return errID
			}
			result, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt")
				VALUES (?,?,?,?,(SELECT COALESCE(MAX(sort),-1)+1 FROM "Skill" WHERE "profileId"=?),?) ON CONFLICT DO NOTHING`), id, profile, edit.Name, *edit.Group, profile, timestampArg(s.dialect, now))
		case "GROUP":
			if edit.Group == nil {
				return ErrValidation
			}
			result, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Skill" SET "group"=? WHERE "profileId"=? AND name=?`), *edit.Group, profile, edit.Name)
		case "RENAME_GROUP":
			if edit.FromGroup == nil || *edit.FromGroup == "" || edit.Group == nil || *edit.Group == "" {
				return ErrValidation
			}
			expected = 0
			for _, item := range current.Items {
				if item.Group == *edit.FromGroup {
					expected++
				}
			}
			if expected == 0 {
				return ErrConflict
			}
			result, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Skill" SET "group"=? WHERE "profileId"=? AND "group"=?`), *edit.Group, profile, *edit.FromGroup)
		case "REMOVE":
			result, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM "Skill" WHERE "profileId"=? AND name=?`), profile, edit.Name)
		default:
			return ErrValidation
		}
		if err != nil {
			return err
		}
		count, err := result.RowsAffected()
		if err != nil {
			return err
		}
		if count != expected {
			return ErrConflict
		}
		return nil
	})
}
