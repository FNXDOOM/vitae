package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// Only these profile-owned rows travel with a plain copy. Shared fields,
// languages, applications, agent searches, startups and scores stay put.
var profileTables = []struct{ table, columns string }{
	{"Skill", `name,sort,"group"`},
	{"Experience", `role,company,location,descriptor,volunteering,"startYear","startMonth","endYear","endMonth","current",bullets,sort`},
	{"Project", `name,link,"startYear","startMonth","endYear","endMonth","current",bullets,sort`},
	{"Education", `degree,school,"startYear","startMonth","endYear","endMonth","current",notes,sort`},
	{"Certification", `name,issuer,year,month,"expiryYear","expiryMonth","credentialId",link,"onResumes",sort`},
	{"Publication", `citation,link,"onResumes",sort`},
	{"Reference", `name,relation,company,email,phone,sort`},
	{"CustomSection", `title,format,"countsAs"`},
	{"CustomItem", `title,subtitle,"startYear","startMonth","endYear","endMonth","current",details,link,"onResumes",sort`},
}

type profileRelation struct{ table, parent, child string }
type managementState struct {
	domain.ProfileManagement
	fallback  string
	lastSort  int64
	updated   time.Time
	ids       map[string][]string
	relations []profileRelation
}

// Fingerprint one consistent snapshot. Child edits and changes to skill
// links do not necessarily advance Profile.updatedAt. Keep only identifiers
// for the subsequent INSERT SELECTs, never the text of the user's entries.
func (s *Store) managementState(ctx context.Context, tx *sql.Tx, id string) (managementState, error) {
	return s.managementStateExcluding(ctx, tx, id, "")
}

// managementStateExcluding keeps a newly created operation's row out of the
// after-clone source-list comparison. Changed source content is still hashed.
func (s *Store) managementStateExcluding(ctx context.Context, tx *sql.Tx, id string, excludeID string) (managementState, error) {
	state := managementState{ProfileManagement: domain.ProfileManagement{ProfileID: id}, ids: make(map[string][]string)}
	h := sha256.New()
	enc := json.NewEncoder(h)
	if err := enc.Encode(id); err != nil {
		return state, err
	}
	var updated timestamp
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT name,"updatedAt" FROM "Profile" WHERE id=?`), id).Scan(&state.Name, &updated); err != nil {
		return state, notFoundOrWrap("profile", err)
	}
	state.updated = updated.Time
	// Bound the work even for unexpectedly large imports. Never operate on
	// a truncated collection.
	remaining := 20000
	scan := func(label, query string, args ...any) error {
		if err := enc.Encode(label); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.rebind(query), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		cols, err := rows.Columns()
		if err != nil {
			return err
		}
		values := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range values {
			dest[i] = &values[i]
		}
		for rows.Next() {
			if remaining == 0 {
				return ErrConflict
			}
			remaining--
			if err := rows.Scan(dest...); err != nil {
				return err
			}
			rowID, ok := values[0].(string)
			if !ok {
				return ErrConflict
			}
			if label == "profiles" && excludeID != "" && rowID == excludeID {
				continue
			}
			if err := enc.Encode(values); err != nil {
				return err
			}
			switch label {
			case "profiles":
				rank, ok := values[2].(int64)
				if !ok {
					return ErrConflict
				}
				state.lastSort = rank
				if rowID != id && !state.CanDelete {
					state.fallback = rowID
					state.FallbackName, _ = values[1].(string)
					state.CanDelete = true
				}
			case "profile", "PostingScore", "Startup":
				// Revision only.
			case "Application":
				state.Applications++
			case "AgentSearch":
				state.Searches++
			case "ExperienceSkill", "ProjectSkill", "CustomItem":
				child, ok := values[1].(string)
				if !ok {
					return ErrConflict
				}
				if label != "CustomItem" && (values[2] != id || values[3] != id) {
					return ErrConflict
				}
				state.relations = append(state.relations, profileRelation{label, rowID, child})
			default:
				state.ids[label] = append(state.ids[label], rowID)
			}
		}
		return rows.Err()
	}
	if err := scan("profiles", `SELECT id,name,sort,"createdAt" FROM "Profile" ORDER BY sort,"createdAt",id`); err != nil {
		return state, err
	}
	if err := scan("profile", `SELECT id,headline,summary,"levelFrom","levelTo",workplace,"workplaceSeenAt",settings,"updatedAt" FROM "Profile" WHERE id=?`, id); err != nil {
		return state, err
	}
	for _, spec := range profileTables {
		query := `SELECT id,` + spec.columns + `,"createdAt"`
		if spec.table != "Skill" {
			query += `,"updatedAt"`
		}
		query += ` FROM "` + spec.table + `" WHERE "profileId"=? ORDER BY id`
		if spec.table == "CustomItem" {
			query = `SELECT "sectionId",id,` + spec.columns + `,"createdAt","updatedAt" FROM "CustomItem"
				WHERE "sectionId" IN (SELECT id FROM "CustomSection" WHERE "profileId"=?) ORDER BY id`
		}
		if err := scan(spec.table, query, id); err != nil {
			return state, err
		}
	}
	for _, link := range []struct{ parent, key string }{{"Experience", "experienceId"}, {"Project", "projectId"}} {
		// A cross-profile link would cause a deletion to edit another profile.
		query := `SELECT p.id,k.id,p."profileId",k."profileId" FROM "` + link.parent + `Skill" l
			JOIN "` + link.parent + `" p ON l."` + link.key + `"=p.id JOIN "Skill" k ON k.id=l."skillId"
			WHERE p."profileId"=? OR k."profileId"=? ORDER BY p.id,k.id`
		if err := scan(link.parent+"Skill", query, id, id); err != nil {
			return state, err
		}
	}
	for _, table := range []string{"Application", "AgentSearch", "Startup"} {
		if err := scan(table, `SELECT id,"updatedAt" FROM "`+table+`" WHERE "profileId"=? ORDER BY id`, id); err != nil {
			return state, err
		}
	}
	if err := scan("PostingScore", `SELECT source,"externalId","updatedAt" FROM "PostingScore" WHERE "profileId"=? ORDER BY source,"externalId"`, id); err != nil {
		return state, err
	}
	state.Revision = hex.EncodeToString(h.Sum(nil))
	return state, nil
}

func (s *Store) ProfileManagement(ctx context.Context, id string) (domain.ProfileManagement, error) {
	var state managementState
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		var err error
		state, err = s.managementState(ctx, tx, id)
		return err
	})
	return state.ProfileManagement, err
}

func (s *Store) ManageProfile(ctx context.Context, token, id, key string, c domain.ProfileCommand, now time.Time) (string, bool, error) {
	name := documentTrim(c.Name)
	if (c.Action == "CREATE") != (c.Levels != nil) || (c.Action == "DELETE") != c.Confirm ||
		(c.Action != "DELETE" && (name == "" || !validBasicText(name, 60))) || (c.Action == "DELETE" && c.Name != "") {
		return "", false, ErrValidation
	}
	var levels *domain.ProfileLevels
	switch c.Action {
	case "CREATE":
		levels = profileLevels(c.Levels.From, c.Levels.To)
		if levels == nil {
			return "", false, ErrValidation
		}
	case "COPY", "RENAME", "DELETE":
	default:
		return "", false, ErrValidation
	}
	binding, operation, err := writeReceipt(token, id, "", key, "profileManagement", c)
	if err != nil {
		return "", false, err
	}
	var selected string
	var replay bool
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		selected, replay = "", false
		if s.dialect == DialectPostgres {
			// Acquire before the repeatable-read snapshot. Coordinate the last
			// profile check with browser deletes. Never wait behind a writer.
			lock := `LOCK TABLE "Profile" IN EXCLUSIVE MODE NOWAIT`
			if c.Action == "DELETE" {
				lock = `LOCK TABLE "Profile","Skill","Experience","ExperienceSkill","Project","ProjectSkill",
					"Education","Certification","Publication","Reference","CustomSection","CustomItem",
					"Application","AgentSearch","Startup","PostingScore" IN EXCLUSIVE MODE NOWAIT`
			}
			if _, err := tx.ExecContext(ctx, lock); err != nil {
				var state interface{ SQLState() string }
				if errors.As(err, &state) && state.SQLState() == "55P03" {
					return ErrConflict
				}
				return err
			}
		}
		if err := s.requireWritableToken(ctx, tx, token, now); err != nil {
			return err
		}
		// A successful DELETE removed its own scope. Check the token-bound
		// receipt first, without ever repeating the mutation or selection.
		var saved string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT operation,"resourceId" FROM "MobileRequest" WHERE "key"=? AND "tokenId"=?`), binding, token).Scan(&saved, &selected)
		if err == nil {
			if saved != operation {
				return ErrConflict
			}
			replay = true
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		state, err := s.managementState(ctx, tx, id)
		if err != nil {
			return err
		}
		if state.Revision != c.Revision {
			return ErrConflict
		}
		stamp := timestampArg(s.dialect, now)
		switch c.Action {
		case "RENAME":
			selected = id
			err = checkProfileInsert(tx.ExecContext(ctx, s.rebind(`UPDATE "Profile" SET name=?,"updatedAt"=? WHERE id=?`), name, timestampArg(s.dialect, nextEntryRevision(now, state.updated)), id))
		case "DELETE":
			if !state.CanDelete {
				return ErrConflict
			}
			var unresolved bool
			if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "GoProfileTranslation"
				WHERE ("sourceId"=? OR "copyId"=?) AND phase NOT IN ('SUCCEEDED','FAILED_PRE_PROVIDER'))`), id, id).Scan(&unresolved); err != nil {
				return err
			}
			if unresolved {
				return ErrConflict
			}
			selected = state.fallback
			if _, err = tx.ExecContext(ctx, s.rebind(`UPDATE "AgentSearch" SET "profileId"=?,"updatedAt"=? WHERE "profileId"=?`), selected, stamp, id); err != nil {
				return err
			}
			// The existing foreign keys detach applications and startups,
			// cascade owned rows and leave document snapshots intact.
			err = checkProfileInsert(tx.ExecContext(ctx, s.rebind(`DELETE FROM "Profile" WHERE id=?`), id))
		case "CREATE", "COPY":
			if state.lastSort >= 2147483647 {
				return ErrConflict
			}
			selected, err = randomid.New("profile_")
			if err != nil {
				return err
			}
			if c.Action == "CREATE" {
				err = checkProfileInsert(tx.ExecContext(ctx, s.rebind(`INSERT INTO "Profile" (id,name,sort,"levelFrom","levelTo","createdAt","updatedAt") VALUES (?,?,?,?,?,?,?)`), selected, name, state.lastSort+1, levels.From, levels.To, stamp, stamp))
			} else {
				err = s.copyProfile(ctx, tx, state, selected, name, now)
			}
		}
		if err != nil {
			return err
		}
		if c.Action != "RENAME" {
			if _, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('openProfileId',?,?)
				ON CONFLICT ("key") DO UPDATE SET value=excluded.value,"updatedAt"=excluded."updatedAt"`), selected, stamp); err != nil {
				return err
			}
		}
		return checkProfileInsert(tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt") VALUES (?,?,?,?,?) ON CONFLICT ("key") DO NOTHING`), binding, token, operation, selected, stamp))
	})
	return selected, replay, err
}

func (s *Store) copyProfile(ctx context.Context, tx *sql.Tx, state managementState, id, name string, now time.Time) error {
	stamp := timestampArg(s.dialect, now)
	q := `INSERT INTO "Profile" (id,name,sort,headline,summary,"levelFrom","levelTo",workplace,"workplaceSeenAt",settings,"createdAt","updatedAt")
		SELECT ?,?,?,headline,summary,"levelFrom","levelTo",workplace,"workplaceSeenAt",settings,?,? FROM "Profile" WHERE id=?`
	if err := checkProfileInsert(tx.ExecContext(ctx, s.rebind(q), id, name, state.lastSort+1, stamp, stamp, state.ProfileID)); err != nil {
		return err
	}
	mapping := make(map[string]map[string]string)
	for _, spec := range profileTables {
		table := spec.table
		mapping[table] = make(map[string]string)
		owner := `"profileId"`
		if table == "CustomItem" {
			owner = `"sectionId"`
		}
		columns := owner + `,` + spec.columns + `,"createdAt"`
		values := `?,` + spec.columns + `,"createdAt"`
		if table != "Skill" {
			columns += `,"updatedAt"`
			values += `,?`
		}
		query := s.rebind(`INSERT INTO "` + table + `" (id,` + columns + `) SELECT ?,` + values + ` FROM "` + table + `" WHERE id=? AND ` + owner + `=?`)
		clone := func(old, from, to string) error {
			fresh, err := randomid.New("entry_")
			if err != nil {
				return err
			}
			args := []any{fresh, to}
			if table != "Skill" {
				args = append(args, stamp)
			}
			if err := checkProfileInsert(tx.ExecContext(ctx, query, append(args, old, from)...)); err != nil {
				return err
			}
			mapping[table][old] = fresh
			return nil
		}
		for _, old := range state.ids[table] {
			if err := clone(old, state.ProfileID, id); err != nil {
				return err
			}
		}
		if table == "CustomItem" {
			for _, rel := range state.relations {
				if rel.table == table {
					if err := clone(rel.child, rel.parent, mapping["CustomSection"][rel.parent]); err != nil {
						return err
					}
				}
			}
		}
	}
	for _, rel := range state.relations {
		if rel.table == "CustomItem" {
			continue
		}
		parent := strings.TrimSuffix(rel.table, "Skill")
		key := strings.ToLower(parent) + "Id"
		query := `INSERT INTO "` + rel.table + `" ("` + key + `","skillId") VALUES (?,?)`
		if err := checkProfileInsert(tx.ExecContext(ctx, s.rebind(query), mapping[parent][rel.parent], mapping["Skill"][rel.child])); err != nil {
			return err
		}
	}
	sections := mapping["CustomSection"]
	if len(sections) == 0 {
		return nil
	}
	prefs, err := s.profilePreferences(ctx, tx, id)
	if err != nil {
		return err
	}
	raw, exists := prefs.settings["resumeSections"]
	if !exists {
		return nil
	}
	remapped, err := copySectionLayout(raw, sections)
	if err != nil {
		return err
	}
	prefs.settings["resumeSections"] = remapped
	return s.savePreferences(ctx, tx, id, prefs, now)
}

// Layout is JSON encoded inside a string setting. Rewrite only section
// references, never free text or arbitrary profile preferences.
func copySectionLayout(raw json.RawMessage, ids map[string]string) (json.RawMessage, error) {
	var text string
	var layout map[string]json.RawMessage
	if json.Unmarshal(raw, &text) != nil || json.Unmarshal([]byte(text), &layout) != nil || layout == nil {
		return nil, ErrConflict
	}
	rename := func(key string) string {
		if old, ok := strings.CutPrefix(key, "custom:"); ok && ids[old] != "" {
			return "custom:" + ids[old]
		}
		return key
	}
	for _, field := range []string{"order", "off"} {
		if value, ok := layout[field]; ok {
			var keys []string
			if json.Unmarshal(value, &keys) != nil {
				return nil, ErrConflict
			}
			for i, k := range keys {
				keys[i] = rename(k)
			}
			layout[field], _ = json.Marshal(keys)
		}
	}
	if value, ok := layout["titles"]; ok {
		var titles map[string]json.RawMessage
		if json.Unmarshal(value, &titles) != nil {
			return nil, ErrConflict
		}
		out := make(map[string]json.RawMessage)
		for k, v := range titles {
			out[rename(k)] = v
		}
		layout["titles"], _ = json.Marshal(out)
	}
	b, err := json.Marshal(layout)
	if err != nil {
		return nil, err
	}
	return json.Marshal(string(b))
}
