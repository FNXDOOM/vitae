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
)

// Only these fixed identifiers enter SQL. Both lists have three text fields
// and the same date span. Only projects can provide evidence for skills.
type entrySection struct {
	table, order string
	text         [3]string
}

func sectionFor(kind domain.EntryKind) (entrySection, error) {
	switch kind {
	case domain.Projects:
		return entrySection{`"Project"`, "projectOrder", [3]string{"name", "link", "bullets"}}, nil
	case domain.Education:
		return entrySection{`"Education"`, "educationOrder", [3]string{"degree", "school", "notes"}}, nil
	default:
		return entrySection{}, ErrValidation
	}
}

const spanColumns = `"startYear","startMonth","endYear","endMonth","current"`
const entryScope = ` WHERE "profileId"=? AND id=?`

func (section entrySection) query() string {
	return `SELECT id,"updatedAt",` + spanColumns + `,` + strings.Join(section.text[:], ",") + ` FROM ` + section.table + ` WHERE "profileId"=?`
}

func (section entrySection) scan(row rowScanner) (domain.ProfileEntry, error) {
	var item domain.ProfileEntry
	var rev timestamp
	var a, b, c string
	err := row.Scan(&item.ID, &rev, &item.StartYear, &item.StartMonth, &item.EndYear, &item.EndMonth, &item.Current, &a, &b, &c)
	item.Revision = rev.Time.UTC()
	if section.order == "projectOrder" {
		item.ProjectFields = &domain.ProjectFields{Name: a, Link: b, Bullets: c, SkillIDs: []string{}}
	} else {
		item.EducationFields = &domain.EducationFields{Degree: a, School: b, Notes: c}
	}
	return item, err
}

func (s *Store) ProfileEntries(ctx context.Context, kind domain.EntryKind, profile, after string, choices bool) (domain.ProfileEntryPage, error) {
	const size = 25
	var page domain.ProfileEntryPage
	section, err := sectionFor(kind)
	if err != nil {
		return page, err
	}
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		page = domain.ProfileEntryPage{ProfileID: profile}
		var exists string
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT id FROM "Profile" WHERE id=?`), profile).Scan(&exists); err != nil {
			return notFoundOrWrap("profile", err)
		}
		items, err := querySnapshotRows(ctx, s, tx, section.query()+` AND id>? ORDER BY id LIMIT ?`, []any{profile, after, size + 1}, section.scan)
		if err != nil {
			return err
		}
		if len(items) > size {
			page.NextCursor = &items[size-1].ID
			items = items[:size]
		}
		page.Items = items
		if kind == domain.Projects {
			if err := s.loadProjectLinks(ctx, tx, profile, items); err != nil {
				return err
			}
			if choices {
				page.Skills, err = s.skillChoices(ctx, tx, profile)
			}
		}
		return err
	})
	return page, err
}

// Read all links in the same snapshot as the page. Web link changes do not
// necessarily advance updatedAt; later writes compare this ordered list too.
func (s *Store) loadProjectLinks(ctx context.Context, tx *sql.Tx, profile string, items []domain.ProfileEntry) error {
	if len(items) == 0 {
		return nil
	}
	args := []any{profile}
	projects := make(map[string]*domain.ProjectFields, len(items))
	for _, item := range items {
		projects[item.ID] = item.ProjectFields
		args = append(args, item.ID)
	}
	query := `SELECT l."projectId",s.id FROM "ProjectSkill" l
		LEFT JOIN "Skill" s ON s.id=l."skillId" AND s."profileId"=?
		WHERE l."projectId" IN (?` + strings.Repeat(",?", len(items)-1) + `) ORDER BY l."projectId",l."skillId"`
	rows, err := tx.QueryContext(ctx, s.rebind(query), args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var project string
		var skill sql.NullString
		if err := rows.Scan(&project, &skill); err != nil {
			return err
		}
		fields := projects[project]
		if fields == nil || !skill.Valid || len(fields.SkillIDs) >= maxProfileSkills {
			return ErrConflict
		}
		fields.SkillIDs = append(fields.SkillIDs, skill.String)
	}
	return rows.Err()
}

func validProfileEntry(kind domain.EntryKind, e *domain.ProfileEntry) bool {
	if e == nil || e.ID == "" || e.Revision.IsZero() {
		return false
	}
	inRange := func(n *int, min, max int) bool { return n == nil || *n >= min && *n <= max }
	if !inRange(e.StartYear, 1900, 2100) || !inRange(e.EndYear, 1900, 2100) ||
		!inRange(e.StartMonth, 1, 12) || !inRange(e.EndMonth, 1, 12) {
		return false
	}
	if kind == domain.Projects {
		return e.ProjectFields != nil && e.EducationFields == nil && e.SkillIDs != nil && len(e.SkillIDs) <= maxProfileSkills &&
			validBasicText(e.Name, 200) && validBasicText(e.Link, 500) && validBasicText(e.Bullets, 10000)
	}
	return e.EducationFields != nil && e.ProjectFields == nil && validBasicText(e.Degree, 200) && validBasicText(e.School, 200) && validBasicText(e.Notes, 5000)
}

func (s *Store) ChangeProfileEntry(ctx context.Context, kind domain.EntryKind, token, profile, key string, c domain.ProfileEntryCommand, now time.Time) (string, bool, error) {
	section, err := sectionFor(kind)
	if err != nil {
		return "", false, err
	}
	namespace := string(kind)
	var created string
	if c.Action == "CREATE" {
		created = namespace + "_" + auth.HashToken(namespace+"-id\n"+token+"\n"+key)
	} else if !validProfileEntry(kind, c.Entry) {
		return "", false, ErrValidation
	}
	if c.Action == "RESTORE" {
		namespace += "Restore"
	}
	replay, err := s.applicationWrite(ctx, token, profile, "", key, namespace, c, time.Time{}, now, func(tx *sql.Tx, _ domain.Application) error {
		if c.Action == "CREATE" {
			item := domain.ProfileEntry{ID: created}
			if kind == domain.Projects {
				item.ProjectFields = &domain.ProjectFields{}
			} else {
				item.EducationFields = &domain.EducationFields{}
			}
			return s.insertProfileEntry(ctx, tx, section, profile, item, now)
		}
		item := *c.Entry
		if c.Action == "RESTORE" {
			removal := c
			removal.Action = "REMOVE"
			if err := s.requireRemoval(ctx, tx, token, profile, key, string(kind), removal); err != nil {
				return err
			}
			if err := s.insertProfileEntry(ctx, tx, section, profile, item, now); err != nil {
				return err
			}
			if kind == domain.Projects {
				return s.restoreSkillLinks(ctx, tx, profile, projectLinksTable, item.ID, item.SkillIDs)
			}
			return nil
		}
		current, err := section.scan(tx.QueryRowContext(ctx, s.rebind(section.query()+` AND id=?`), profile, item.ID))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if !current.Revision.Equal(item.Revision) {
			return ErrConflict
		}
		if kind == domain.Projects {
			if err := s.loadProjectLinks(ctx, tx, profile, []domain.ProfileEntry{current}); err != nil {
				return err
			}
			if !slices.Equal(current.SkillIDs, item.SkillIDs) {
				return ErrConflict
			}
		}
		if c.Action != "SAVE" && !reflect.DeepEqual(current, item) {
			return ErrConflict
		}
		stamp := timestampArg(s.dialect, nextEntryRevision(now, item.Revision))
		switch c.Action {
		case "SAVE":
			query := `UPDATE ` + section.table + ` SET ` + strings.Join(section.text[:], `=?,`) + `=?,
				"startYear"=?,"startMonth"=?,"endYear"=?,"endMonth"=?,"current"=?,"updatedAt"=?` + entryScope
			_, err = tx.ExecContext(ctx, s.rebind(query), append(entryValues(item), stamp, profile, item.ID)...)
		case "REMOVE":
			_, err = tx.ExecContext(ctx, s.rebind(`DELETE FROM `+section.table+entryScope), profile, item.ID)
		case "LINK", "ATTACH":
			if kind != domain.Projects {
				return ErrValidation
			}
			change := skillLinkChange{entryID: item.ID, skillID: c.SkillID, name: c.Name, attached: c.Attached}
			if err := s.changeSkillLink(ctx, tx, profile, projectLinksTable, change, now); err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Project" SET "updatedAt"=?`+entryScope), stamp, profile, item.ID)
		default:
			return ErrValidation
		}
		return err
	})
	return created, replay, err
}

func entryValues(item domain.ProfileEntry) []any {
	var fields []any
	if item.ProjectFields != nil {
		fields = []any{item.Name, item.Link, item.Bullets}
	} else {
		fields = []any{item.Degree, item.School, item.Notes}
	}
	return append(fields, item.StartYear, item.StartMonth, item.EndYear, item.EndMonth, item.Current)
}

func nextEntryRevision(now, previous time.Time) time.Time {
	next := now.Truncate(time.Millisecond)
	if !next.After(previous) {
		return previous.Add(time.Millisecond)
	}
	return next
}

func (s *Store) insertProfileEntry(ctx context.Context, tx *sql.Tx, section entrySection, profile string, item domain.ProfileEntry, now time.Time) error {
	var settings jsonColumn
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT settings FROM "Profile" WHERE id=?`), profile).Scan(&settings); err != nil {
		return err
	}
	var prefs map[string]json.RawMessage
	var order string
	manual := settings.Valid && json.Unmarshal(settings.Raw, &prefs) == nil && json.Unmarshal(prefs[section.order], &order) == nil && order == "manual"
	var first, last int64
	bounds := `SELECT COALESCE(MIN(sort),1),COALESCE(MAX(sort),-1) FROM ` + section.table + ` WHERE "profileId"=?`
	if err := tx.QueryRowContext(ctx, s.rebind(bounds), profile).Scan(&first, &last); err != nil {
		return err
	}
	rank := last + 1
	if manual && item.Revision.IsZero() {
		rank = first - 1
	}
	if rank < -2147483648 || rank > 2147483647 {
		return ErrConflict
	}
	query := `INSERT INTO ` + section.table + ` (` + strings.Join(section.text[:], ",") + `,` + spanColumns + `,id,"profileId",sort,"createdAt","updatedAt")
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT DO NOTHING`
	values := append(entryValues(item), item.ID, profile, rank, timestampArg(s.dialect, now), timestampArg(s.dialect, nextEntryRevision(now, item.Revision)))
	result, err := tx.ExecContext(ctx, s.rebind(query), values...)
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
