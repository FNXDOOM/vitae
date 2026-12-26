package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const skillRolesQuery = `SELECT id,role,company,"updatedAt" FROM "Experience" WHERE "profileId"=? ORDER BY sort,id`

// Mirror extractedSchema before relying on any indexed requirement. An invalid
// extraction must not invalidate a separately valid saved match.
func legacySkills(raw string) []string {
	if raw == "" || len(raw) > 524288 {
		return nil
	}
	return extractedSkillNames(raw, 100)
}

func extractedSkillNames(raw string, limit int) []string {
	var data map[string]any
	if json.Unmarshal([]byte(raw), &data) != nil {
		return nil
	}
	nullableStrings := func(row map[string]any, keys ...string) bool {
		for _, key := range keys {
			value, exists := row[key]
			if !exists {
				return false
			}
			if _, ok := value.(string); !ok && value != nil {
				return false
			}
		}
		return true
	}
	if !nullableStrings(data, "title", "company", "role", "location", "mode", "salary", "deadline", "language") {
		return nil
	}
	if _, ok := data["asksForReferences"].(bool); !ok {
		return nil
	}
	if date, ok := data["deadline"].(string); ok {
		if _, err := time.Parse("2006-01-02", date); err != nil {
			return nil
		}
	}
	list, ok := data["requirements"].([]any)
	if !ok || (limit > 0 && len(list) > limit) {
		return nil
	}
	names := make([]string, len(list))
	for i, value := range list {
		row, ok := value.(map[string]any)
		if !ok || !nullableStrings(row, "skill", "language") {
			return nil
		}
		if _, ok := row["text"].(string); !ok {
			return nil
		}
		years, exists := row["years"]
		if _, number := years.(float64); !exists || (!number && years != nil) {
			return nil
		}
		switch row["kind"] {
		case "skill":
			names[i], _ = row["skill"].(string)
		case "years", "language", "other":
		default:
			return nil
		}
	}
	return names
}

// A choice is valid only for this profile and this revision of the role.
func roleChoice(profile, id, role, company string, updated time.Time) domain.SkillRole {
	label := strings.TrimSpace(role)
	if strings.TrimSpace(company) != "" {
		if label != "" {
			label += " · "
		}
		label += strings.TrimSpace(company)
	}
	if label == "" {
		label = "Untitled role"
	}
	return domain.SkillRole{Label: label, Handle: auth.HashToken(profile + "\x00" + id + "\x00" + updated.UTC().Format(time.RFC3339Nano) + "\x00" + label)}
}

func (s *Store) SkillRoles(ctx context.Context, profile, after string) ([]domain.SkillRole, error) {
	rows, err := s.db.QueryContext(ctx, s.rebind(skillRolesQuery), profile)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var roles []domain.SkillRole
	for rows.Next() {
		var id, role, company string
		var stamp nullTimestamp
		if err := rows.Scan(&id, &role, &company, &stamp); err != nil {
			return nil, err
		}
		choice := roleChoice(profile, id, role, company, stamp.Time)
		if after != "" {
			if choice.Handle == after {
				after = ""
			}
			continue
		}
		roles = append(roles, choice)
		if len(roles) == 100 {
			break
		}
	}
	if after != "" && rows.Err() == nil {
		return nil, ErrConflict
	}
	return roles, rows.Err()
}

func (s *Store) linkSkillRole(ctx context.Context, tx *sql.Tx, profile, skill string, d *domain.SkillAddition, now time.Time) (string, string, error) {
	rows, err := tx.QueryContext(ctx, s.rebind(skillRolesQuery), profile)
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	var id, role, company string
	var stamp nullTimestamp
	found := false
	for rows.Next() {
		if err := rows.Scan(&id, &role, &company, &stamp); err != nil {
			return "", "", err
		}
		if roleChoice(profile, id, role, company, stamp.Time).Handle == d.Role {
			found = true
			break
		}
	}
	if err := rows.Err(); err != nil {
		return "", "", err
	}
	if !found {
		return "", "", ErrConflict
	}
	if err := rows.Close(); err != nil {
		return "", "", err
	}
	query := `SELECT bullets FROM "Experience" WHERE id=? AND "profileId"=?`
	if s.dialect == DialectPostgres {
		query += ` FOR UPDATE`
	}
	var bullets string
	if err := tx.QueryRowContext(ctx, s.rebind(query), id, profile).Scan(&bullets); err != nil {
		return "", "", err
	}
	if _, err := tx.ExecContext(ctx, s.rebind(`INSERT INTO "ExperienceSkill" ("experienceId","skillId") VALUES (?,?) ON CONFLICT DO NOTHING`), id, skill); err != nil {
		return "", "", err
	}
	if line := strings.TrimSpace(d.Evidence); line != "" {
		bullets = strings.TrimRight(bullets, " \t\r\n")
		if bullets != "" {
			bullets += "\n"
		}
		if !now.Truncate(time.Millisecond).After(stamp.Time) {
			now = stamp.Time.Add(time.Millisecond)
		}
		if _, err := tx.ExecContext(ctx, s.rebind(`UPDATE "Experience" SET bullets=?,"updatedAt"=? WHERE id=? AND "profileId"=?`), bullets+line, timestampArg(s.dialect, now), id, profile); err != nil {
			return "", "", err
		}
	}
	where := strings.TrimSpace(company)
	if where == "" {
		where = strings.TrimSpace(role)
	}
	if where == "" {
		return id, "In a role", nil
	}
	return id, "At " + where, nil
}

// The application and receipt are locked by applicationWrite. Only the engine's
// exact suggestion can become a profile entry, never arbitrary client text.
func (s *Store) addMatchSkill(ctx context.Context, tx *sql.Tx, profile string, a domain.Application, c domain.ActivityChange, now time.Time) error {
	items, err := s.activityMatch(ctx, tx, a.ID)
	if err != nil {
		return err
	}
	d := c.Skill
	if d == nil || d.Index == nil || *d.Index < 0 || *d.Index >= len(items) {
		return ErrConflict
	}
	item := items[*d.Index]
	if item.Result != "gap" || item.Requirement != c.Text || item.KnownGapID != "" || item.Addable == "" || item.Addable != d.Name {
		return ErrConflict
	}
	var raw string
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT CAST("match" AS TEXT) FROM "Application" WHERE id=?`), a.ID).Scan(&raw); err != nil {
		return err
	}
	var saved map[string]any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&saved); err != nil {
		return ErrConflict
	}
	list, ok := saved["items"].([]any)
	if !ok || len(list) != len(items) {
		return ErrConflict
	}
	entry, ok := list[*d.Index].(map[string]any)
	if !ok {
		return ErrConflict
	}
	id, err := randomid.New("skill_")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "Skill" (id,"profileId",name,sort,"createdAt")
		VALUES (?,?,?,(SELECT COALESCE(MAX(sort),-1)+1 FROM "Skill" WHERE "profileId"=?),?) ON CONFLICT DO NOTHING`), id, profile, d.Name, profile, timestampArg(s.dialect, now))
	if err != nil {
		return err
	}
	var name string
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT id,name FROM "Skill" WHERE "profileId"=? AND name=?`), profile, d.Name).Scan(&id, &name)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	entry["skill"], entry["result"], entry["note"] = name, "partial", "In your skills, but not linked to a role yet"
	if d.Role != "" {
		role, note, err := s.linkSkillRole(ctx, tx, profile, id, d, now)
		if err != nil {
			return err
		}
		entry["result"], entry["experienceIds"], entry["note"] = "covered", []string{role}, note
	}
	updated, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	if len(updated) > 524288 {
		return ErrValidation
	}
	if !now.Truncate(time.Millisecond).After(a.UpdatedAt) {
		now = a.UpdatedAt.Add(time.Millisecond)
	}
	_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET "match"=`+s.jsonPlaceholder()+`,"updatedAt"=? WHERE id=? AND "profileId"=?`), string(updated), timestampArg(s.dialect, now), a.ID, profile)
	return err
}
