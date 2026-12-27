package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// Every area owns a bounded projection. Commands are checked against the
// same projection inside the write transaction, never a client-supplied list.
type workspace struct {
	*Store
	domain.WorkspaceScope
	ctx             context.Context
	tx              *sql.Tx
	now             time.Time
	stamp           any
	token, resource string
	items           []workspaceRow
	view            workspaceRow
	private         []any
	portals         map[string]map[string]json.RawMessage
}
type workspaceRow = map[string]any
type command map[string]any

func (c command) exact(keys ...string) bool {
	if len(c) != len(keys)+2 {
		return false
	}
	for _, key := range keys {
		if _, ok := c[key]; !ok {
			return false
		}
	}
	return true
}
func (c command) str(key string) string { v, _ := c[key].(string); return v }
func (c command) text(key string, max int) bool {
	v, ok := c[key].(string)
	return ok && validBasicText(v, max)
}
func (c command) integer(key string, min, max int) bool {
	v, ok := c[key].(float64)
	return ok && v >= float64(min) && v <= float64(max) && v == float64(int(v))
}
func (c command) boolean(key string) bool                { _, ok := c[key].(bool); return ok }
func (c command) one(key string, entries ...string) bool { return slices.Contains(entries, c.str(key)) }
func findRow(items []workspaceRow, id string) workspaceRow {
	for _, item := range items {
		if item["id"] == id {
			return item
		}
	}
	return nil
}
func (w *workspace) exec(query string, args ...any) error {
	_, err := w.tx.ExecContext(w.ctx, w.rebind(query), args...)
	return err
}
func (w *workspace) one(query string, args ...any) error {
	return checkProfileInsert(w.tx.ExecContext(w.ctx, w.rebind(query), args...))
}
func (w *workspace) row(query string, args ...any) *sql.Row {
	return w.tx.QueryRowContext(w.ctx, w.rebind(query), args...)
}

// SQL projections use explicit column aliases. Prefix private revision
// inputs with "_" and boolean expressions with "bool_" (SQLite uses 0/1).
func (w *workspace) rows(query string, args ...any) ([]workspaceRow, error) {
	rows, err := w.tx.QueryContext(w.ctx, w.rebind(query), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	names, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	values := make([]any, len(names))
	dest := make([]any, len(names))
	for i := range values {
		dest[i] = &values[i]
	}
	out := []workspaceRow{}
	for rows.Next() {
		if len(out) >= 5000 {
			return nil, ErrConflict
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		item := workspaceRow{}
		for i, k := range names {
			v := values[i]
			if b, ok := v.([]byte); ok {
				v = string(b)
			}
			switch {
			case strings.HasPrefix(k, "_"):
				w.private = append(w.private, v)
			case strings.HasPrefix(k, "bool_"):
				var flag flexibleBool
				if err := flag.Scan(v); err != nil {
					return nil, err
				}
				item[k[5:]] = flag.Value
			default:
				item[k] = v
			}
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (w *workspace) load() error {
	if err := w.lockProfile(w.ctx, w.tx, w.Profile, false); err != nil {
		return err
	}
	return w.loadSnapshot()
}

func (w *workspace) loadSnapshot() error {
	w.view = workspaceRow{"area": w.Area, "profileId": w.Profile, "applicationId": w.Application}
	w.items = []workspaceRow{}
	var err error
	switch w.Area {
	case "facts":
		if w.Application != "" {
			var id string
			if err := w.row(`SELECT id FROM "Application" WHERE id=? AND "profileId"=? AND NOT "awaitingReview"`, w.Application, w.Profile).Scan(&id); err != nil {
				return notFoundOrWrap("application", err)
			}
		}
		w.items, err = w.rows(`SELECT id,text,sort,"updatedAt" AS _stamp FROM "Fact" WHERE COALESCE("applicationId",'')=? ORDER BY sort,"createdAt",id`, w.Application)
	case "gap":
		w.items, err = w.rows(`SELECT id,company,role,"updatedAt" AS _stamp FROM "Experience" WHERE "profileId"=? ORDER BY sort,"createdAt",id`, w.Profile)
		if err == nil {
			_, err = w.rows(`SELECT id AS _id,name AS _name FROM "Skill" WHERE "profileId"=? ORDER BY id`, w.Profile)
		}
	case "startups":
		w.items, err = w.rows(`SELECT id,company,summary,status,notes,"updatedAt" AS _stamp,website AS _site,source AS _source,"externalId" AS _external,
		("applicationId" IS NULL AND ("profileId" IS NULL OR "profileId"=?)) AS bool_linkable FROM "Startup" ORDER BY "createdAt" DESC,id`, w.Profile)
	case "preferences", "agent":
		err = w.loadPreferences()
	case "applications":
		err = w.loadApplications()
	case "postings":
		err = w.loadPostings()
	case "jump":
		err = w.loadJump()
	default:
		return ErrValidation
	}
	if err != nil {
		return err
	}
	w.view["items"] = w.items
	raw, err := json.Marshal([]any{w.view, w.private})
	if err != nil {
		return err
	}
	if len(raw) > 4<<20 {
		return ErrConflict
	}
	w.view["revision"] = auth.HashToken(string(raw))
	return nil
}

func (s *Store) Workspace(ctx context.Context, scope domain.WorkspaceScope, now time.Time) (map[string]any, error) {
	var view workspaceRow
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		w := workspace{Store: s, WorkspaceScope: scope, ctx: ctx, tx: tx, now: now}
		// The read transaction already has a consistent snapshot. FOR SHARE
		// on Profile would make concurrent NOWAIT writers fail for the entire
		// projection. Mutations and link checks still use load() above.
		var id string
		if err := w.row(`SELECT id FROM "Profile" WHERE id=?`, scope.Profile).Scan(&id); err != nil {
			return notFoundOrWrap("profile", err)
		}
		if err := w.loadSnapshot(); err != nil {
			return err
		}
		view = w.view
		return nil
	})
	return view, err
}

// Acquire before the repeatable-read snapshot. Serialize with web writers
// including deletion, list reordering and search attribution. Fail fast.
var workspaceTables = map[string]string{
	"facts":        `"Fact","Application"`,
	"preferences":  `"Setting"`,
	"agent":        `"Setting","AgentSearch","Profile"`,
	"applications": `"Application","StatusEvent","Job","EmailMessage"`,
	"postings":     `"Posting","PostingSearch","PostingFind","AgentCandidate","AgentCandidateSearch","PostingScore","Setting","Application","Profile"`,
	"gap":          `"Profile","Skill","Experience","ExperienceSkill"`,
	"startups":     `"Startup","StartupBlock"`,
}

func (s *Store) ChangeWorkspace(ctx context.Context, scope domain.WorkspaceScope, token, key string, input map[string]any, now time.Time) (bool, error) {
	tables, ok := workspaceTables[scope.Area]
	if scope.Area == "agent" && scope.SearchDefaults {
		tables += `,"ProfileField"`
	}
	if scope.Area == "applications" && input["action"] == "DELETE" {
		tables += `,"Fact","Document","DocumentVersion","ChatMessage","Offer","Interview","KnownGap","Note","GmailReplyDelivery"`
	}
	if !ok {
		return false, ErrValidation
	}
	binding, operation, err := writeReceipt(token, scope.Profile, scope.Application, key, "workspace."+scope.Area, input)
	if err != nil {
		return false, err
	}
	var replay bool
	err = s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		replay = false
		w := workspace{Store: s, WorkspaceScope: scope, ctx: ctx, tx: tx, now: now, stamp: timestampArg(s.dialect, now), token: token, resource: scope.Profile}
		if s.dialect == DialectPostgres {
			if err := w.exec("LOCK TABLE " + tables + " IN EXCLUSIVE MODE NOWAIT"); err != nil {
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
		var saved string
		err := w.row(`SELECT operation FROM "MobileRequest" WHERE "key"=? AND "tokenId"=?`, binding, token).Scan(&saved)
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
		if err := w.load(); err != nil {
			return err
		}
		if input["revision"] != w.view["revision"] {
			return ErrConflict
		}
		if err := w.apply(maps.Clone(input)); err != nil {
			return err
		}
		return w.one(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt") VALUES (?,?,?,?,?) ON CONFLICT ("key") DO NOTHING`, binding, token, operation, w.resource, w.stamp)
	})
	return replay, err
}

func (w *workspace) apply(c command) error {
	switch w.Area {
	case "facts":
		return w.changeFact(c)
	case "applications":
		return w.changeApplication(c)
	case "preferences":
		return w.changePreferences(c)
	case "agent":
		return w.changeAgent(c)
	case "startups":
		return w.changeStartup(c)
	case "postings":
		return w.changePosting(c)
	case "gap":
		if c["action"] != "ADD" || !c.exact("name", "roleId", "evidence") || !c.text("name", 100) || !c.text("roleId", 200) || !c.text("evidence", 500) || documentTrim(c.str("name")) == "" {
			return ErrValidation
		}
		role := c.str("roleId")
		if role != "" && findRow(w.items, role) == nil {
			return ErrConflict
		}
		if role == "" && c.str("evidence") != "" {
			return ErrValidation
		}
		return w.addAskedSkill(w.ctx, w.tx, w.Profile, documentTrim(c.str("name")), domain.AskedSkillEdit{RoleID: role, Did: c.str("evidence")}, w.now)
	}
	return ErrValidation
}

func (w *workspace) changeFact(c command) error {
	if w.Application == "" {
		if c["confirmShared"] != true {
			return ErrValidation
		}
		delete(c, "confirmShared")
	}
	id := c.str("id")
	item := findRow(w.items, id)
	// Retain only a digest on the device-bound removal receipt. The open
	// editor supplies the original content and rank when requesting Undo.
	digest := func(id, text string, rank any) string {
		raw, _ := json.Marshal([]any{w.Profile, w.Application, id, text, rank})
		return auth.HashToken(string(raw))
	}
	switch c["action"] {
	case "REMOVE":
		if !c.exact("id") || id == "" {
			return ErrValidation
		}
		if item == nil {
			return ErrConflict
		}
		w.resource = digest(id, item["text"].(string), item["sort"])
		return w.one(`DELETE FROM "Fact" WHERE id=?`, id)
	case "EDIT":
		if !c.exact("id", "text") || !c.text("text", 1000) {
			return ErrValidation
		}
		if item == nil {
			return ErrConflict
		}
		return w.one(`UPDATE "Fact" SET text=?,"updatedAt"=? WHERE id=?`, c["text"], w.stamp, id)
	case "ADD", "UNDO":
		if !c.text("text", 1000) {
			return ErrValidation
		}
		if len(w.items) >= 50 {
			return ErrConflict
		}
		var rank int64
		if c["action"] == "ADD" {
			if !c.exact("text") {
				return ErrValidation
			}
			var err error
			id, err = randomid.New("fact_")
			if err != nil {
				return err
			}
			if err = w.row(`SELECT COALESCE(MAX(sort),-1)+1 FROM "Fact"`).Scan(&rank); err != nil {
				return err
			}
		} else {
			if !c.exact("id", "text", "sort", "removalKey") || id == "" || !c.integer("sort", -1<<31, 1<<31-1) || c.str("removalKey") == "" {
				return ErrValidation
			}
			rank = int64(c["sort"].(float64))
			key, _, err := writeReceipt(w.token, w.Profile, w.Application, c.str("removalKey"), "workspace.facts", nil)
			if err != nil {
				return err
			}
			if err = w.one(`UPDATE "MobileRequest" SET "resourceId"='undone' WHERE "key"=? AND "tokenId"=? AND "resourceId"=?`, key, w.token, digest(id, c.str("text"), rank)); err != nil {
				return err
			}
		}
		return w.one(`INSERT INTO "Fact" (id,"applicationId",text,sort,"createdAt","updatedAt") VALUES (?,NULLIF(?,''),?,?,?,?) ON CONFLICT (id) DO NOTHING`, id, w.Application, c["text"], rank, w.stamp, w.stamp)
	}
	return ErrValidation
}
