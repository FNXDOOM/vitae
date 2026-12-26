package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

func (s *Store) ExperienceDetails(ctx context.Context, profile, id string, choices bool) (domain.ExperienceDetails, error) {
	var details domain.ExperienceDetails
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		details = domain.ExperienceDetails{ProfileID: profile, Skills: []domain.ExperienceSkill{}}
		var err error
		details.Entry, err = scanExperience(tx.QueryRowContext(ctx, s.rebind(experienceQuery+` AND id=?`), profile, id))
		if err != nil {
			return notFoundOrWrap("experience", err)
		}
		details.SkillIDs, err = s.experienceLinks(ctx, tx, profile, id)
		if err != nil || !choices {
			return err
		}
		details.Skills, err = s.skillChoices(ctx, tx, profile)
		return err
	})
	return details, err
}

func (s *Store) skillChoices(ctx context.Context, tx *sql.Tx, profile string) ([]domain.ExperienceSkill, error) {
	list, err := s.profileSkills(ctx, tx, profile)
	if err != nil {
		return nil, err
	}
	choices := make([]domain.ExperienceSkill, len(list.Items))
	for i, item := range list.Items {
		choices[i] = domain.ExperienceSkill{ID: list.ids[i], Name: item.Name}
	}
	return choices, nil
}

// Refuse inconsistent legacy links rather than leaking IDs or silently losing
// evidence when the role is removed.
func (s *Store) experienceLinks(ctx context.Context, tx *sql.Tx, profile, id string) ([]string, error) {
	ids, err := querySnapshotRows(ctx, s, tx, `SELECT s.id FROM "ExperienceSkill" l
		LEFT JOIN "Skill" s ON s.id=l."skillId" AND s."profileId"=?
		WHERE l."experienceId"=? ORDER BY l."skillId" LIMIT ?`, []any{profile, id, maxProfileSkills + 1}, func(row rowScanner) (string, error) {
		var skill sql.NullString
		if err := row.Scan(&skill); err != nil {
			return "", err
		}
		if !skill.Valid {
			return "", ErrConflict
		}
		return skill.String, nil
	})
	if len(ids) > maxProfileSkills {
		return nil, ErrConflict
	}
	return ids, err
}

func (s *Store) ManageExperience(ctx context.Context, token, profile, key string, c domain.ExperienceCommand, now time.Time) (string, bool, error) {
	namespace := "experienceManage"
	var created string
	switch c.Action {
	case "CREATE":
		// Stable across lost responses without storing any profile text or
		// requiring a second write to save the result of the request.
		created = "role_" + auth.HashToken("experience-id\n"+token+"\n"+key)
	case "RESTORE":
		namespace = "experienceRestore"
	}
	replay, err := s.applicationWrite(ctx, token, profile, "", key, namespace, c, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		if c.Action == "CREATE" {
			return s.insertExperience(ctx, tx, profile, domain.Experience{ExperienceEdit: domain.ExperienceEdit{ID: created}, Volunteering: c.Volunteering}, now)
		}
		if c.Action == "RESTORE" {
			return s.restoreExperience(ctx, tx, token, profile, key, c, now)
		}
		item, err := scanExperience(tx.QueryRowContext(ctx, s.rebind(experienceQuery+` AND id=?`), profile, c.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if !item.Revision.Equal(c.Revision) {
			return ErrConflict
		}
		if c.Action != "VOLUNTEER" {
			ids, err := s.experienceLinks(ctx, tx, profile, c.ID)
			if err != nil {
				return err
			}
			if !slices.Equal(ids, c.SkillIDs) {
				return ErrConflict
			}
		}
		switch c.Action {
		case "REMOVE":
			if c.Entry == nil || !reflect.DeepEqual(item, *c.Entry) {
				return ErrConflict
			}
			_, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM "Experience" WHERE "profileId"=? AND id=?`), profile, c.ID)
			return err
		case "VOLUNTEER":
			item.Volunteering = c.Volunteering
		case "LINK", "ATTACH":
			change := skillLinkChange{entryID: c.ID, skillID: c.SkillID, name: c.Name, attached: c.Attached}
			if err := s.changeSkillLink(ctx, tx, profile, experienceLinksTable, change, now); err != nil {
				return err
			}
		default:
			return ErrValidation
		}
		if !now.Truncate(time.Millisecond).After(item.Revision) {
			now = item.Revision.Add(time.Millisecond)
		}
		_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Experience" SET volunteering=?,"updatedAt"=? WHERE "profileId"=? AND id=?`),
			item.Volunteering, timestampArg(s.dialect, now), profile, c.ID)
		return err
	})
	return created, replay, err
}

func (s *Store) insertExperience(ctx context.Context, tx *sql.Tx, profile string, item domain.Experience, now time.Time) error {
	var settings jsonColumn
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT settings FROM "Profile" WHERE id=?`), profile).Scan(&settings); err != nil {
		return err
	}
	var prefs struct {
		Order string `json:"experienceOrder"`
	}
	manual := settings.Valid && json.Unmarshal(settings.Raw, &prefs) == nil && prefs.Order == "manual"
	var first, last int64
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COALESCE(MIN(sort),1),COALESCE(MAX(sort),-1) FROM "Experience" WHERE "profileId"=?`), profile).Scan(&first, &last); err != nil {
		return err
	}
	rank := last + 1
	// Web Undo always appends. Only a newly created role can prepend.
	if item.Revision.IsZero() && manual {
		rank = first - 1
	}
	if rank < -2147483648 || rank > 2147483647 {
		return ErrConflict
	}
	stamp := timestampArg(s.dialect, now)
	if !now.Truncate(time.Millisecond).After(item.Revision) {
		now = item.Revision.Add(time.Millisecond)
	}
	result, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "Experience"
		(id,"profileId",role,company,location,descriptor,bullets,"startYear","startMonth","endYear","endMonth","current",volunteering,sort,"createdAt","updatedAt")
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`),
		item.ID, profile, item.Role, item.Company, item.Location, item.Descriptor, item.Bullets, item.StartYear, item.StartMonth, item.EndYear, item.EndMonth, item.Current, item.Volunteering, rank, stamp, timestampArg(s.dialect, now))
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) restoreExperience(ctx context.Context, tx *sql.Tx, token, profile, key string, c domain.ExperienceCommand, now time.Time) error {
	if c.Entry == nil {
		return ErrValidation
	}
	c.Action = "REMOVE"
	if err := s.requireRemoval(ctx, tx, token, profile, key, "experienceManage", c); err != nil {
		return err
	}
	if err := s.insertExperience(ctx, tx, profile, *c.Entry, now); err != nil {
		return err
	}
	return s.restoreSkillLinks(ctx, tx, profile, experienceLinksTable, c.ID, c.SkillIDs)
}

func (s *Store) requireRemoval(ctx context.Context, tx *sql.Tx, token, profile, key, namespace string, command any) error {
	binding, want, err := writeReceipt(token, profile, "", key, namespace, command)
	if err != nil {
		return err
	}
	var saved string
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT operation FROM "MobileRequest" WHERE "key"=? AND "tokenId"=?`), binding, token).Scan(&saved)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && saved != want) {
		return ErrConflict
	}
	return err
}

// The two link tables share ownership, name matching and Undo semantics.
type skillLinkTable struct{ table, entryColumn string }

var (
	experienceLinksTable = skillLinkTable{`"ExperienceSkill"`, `"experienceId"`}
	projectLinksTable    = skillLinkTable{`"ProjectSkill"`, `"projectId"`}
)

func (t skillLinkTable) insert() string {
	return `INSERT INTO ` + t.table + ` (` + t.entryColumn + `,"skillId") `
}

func (s *Store) restoreSkillLinks(ctx context.Context, tx *sql.Tx, profile string, table skillLinkTable, entry string, ids []string) error {
	// Bound both parameter count and round trips while the write locks are held.
	for batch := range slices.Chunk(ids, 250) {
		args := []any{entry, profile}
		for _, skill := range batch {
			args = append(args, skill)
		}
		query := table.insert() + `SELECT ?,id FROM "Skill" WHERE "profileId"=? AND id IN (?` + strings.Repeat(",?", len(batch)-1) + `)`
		_, err := tx.ExecContext(ctx, s.rebind(query), args...)
		if err != nil {
			return err
		}
	}
	return nil
}

type skillLinkChange struct {
	entryID, skillID, name string
	attached               bool
}

func (s *Store) resolveProfileSkill(ctx context.Context, tx *sql.Tx, profile string, c skillLinkChange, now time.Time) (string, error) {
	var id string
	query, arg := `SELECT id FROM "Skill" WHERE "profileId"=? AND id=?`, c.skillID
	if c.name != "" {
		// Use the database's native name comparison without changing the
		// original spelling, group, or order of an existing skill.
		query, arg = `SELECT id FROM "Skill" WHERE "profileId"=? AND name=?`, c.name
	}
	err := tx.QueryRowContext(ctx, s.rebind(query), profile, arg).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		if c.name == "" {
			return "", ErrConflict
		}
		var count, rank int64
		err = tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*),COALESCE(MAX(sort),-1) FROM "Skill" WHERE "profileId"=?`), profile).Scan(&count, &rank)
		if err != nil {
			return "", err
		}
		if count >= maxProfileSkills || rank >= 2147483647 {
			return "", ErrConflict
		}
		id, err = randomid.New("skill_")
		if err != nil {
			return "", err
		}
		_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt") VALUES (?,?,?,'',?,?)`), id, profile, c.name, rank+1, timestampArg(s.dialect, now))
	}
	return id, err
}

func (s *Store) changeSkillLink(ctx context.Context, tx *sql.Tx, profile string, table skillLinkTable, c skillLinkChange, now time.Time) error {
	id, err := s.resolveProfileSkill(ctx, tx, profile, c, now)
	if err != nil {
		return err
	}
	if c.name == "" && !c.attached {
		_, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM `+table.table+` WHERE `+table.entryColumn+`=? AND "skillId"=?`), c.entryID, id)
	} else {
		_, err = tx.ExecContext(ctx, s.rebind(table.insert()+`VALUES (?,?) ON CONFLICT DO NOTHING`), c.entryID, id)
	}
	return err
}
