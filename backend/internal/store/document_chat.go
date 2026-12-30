package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// ChatMessage never exposes the saved edit payload or private job inputs.
type ChatMessage struct {
	ID           string                `json:"id"`
	Role         string                `json:"role"`
	Text         string                `json:"text"`
	Target       string                `json:"target,omitempty"`
	CreatedAt    time.Time             `json:"createdAt"`
	Undone       bool                  `json:"undone"`
	UndoRevision string                `json:"undoRevision,omitempty"`
	Documents    []domain.DocumentKind `json:"documents,omitempty"`
	Tone         string                `json:"tone,omitempty"`
	PreviousTone string                `json:"previousTone,omitempty"`
}

type DocumentChat struct {
	Items  []ChatMessage `json:"items"`
	Before string        `json:"before,omitempty"`
}

type chatScope struct {
	token, profile, app string
	updated             timestamp
	tone                string
	documents           []domain.DocumentChangeRequest
}

// As with manual document changes, serialize writers on the application
// before checking identity and locking the individual documents.
func (s *Store) chatScopeTx(ctx context.Context, tx *sql.Tx, token, profile, app string, now time.Time, write bool) (chatScope, error) {
	scope := chatScope{token: token, profile: profile, app: app}
	lock := ""
	if write {
		if s.dialect == DialectPostgres {
			lock = " FOR UPDATE"
		} else if _, err := tx.ExecContext(ctx, `UPDATE "Application" SET id=id WHERE id=? AND "profileId"=?`, app, profile); err != nil {
			return scope, err
		}
	}
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT "updatedAt",tone FROM "Application" WHERE id=? AND "profileId"=? AND "archivedAt" IS NULL AND "awaitingReview"=false`+lock), app, profile).Scan(&scope.updated, &scope.tone); err != nil {
		return scope, notFoundOrWrap("application", err)
	}
	if err := s.requireActiveToken(ctx, tx, token, now, write); err != nil {
		return scope, err
	}
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT d.id,d.kind,d."updatedAt",
		(SELECT v.id FROM "DocumentVersion" v WHERE v."documentId"=d.id ORDER BY v."createdAt" DESC,v.id DESC LIMIT 1)
		FROM "Document" d WHERE d."applicationId"=? ORDER BY d.id`+lock), app)
	if err != nil {
		return scope, err
	}
	defer rows.Close()
	for rows.Next() {
		r := domain.DocumentChangeRequest{ProfileID: profile, ApplicationID: app, ExpectedApplicationRevision: scope.updated.Time}
		var revision timestamp
		var latest sql.NullString
		if err := rows.Scan(&r.DocumentID, &r.Kind, &revision, &latest); err != nil {
			return scope, err
		}
		r.ExpectedDocumentRevision = revision.Time
		r.ExpectedLatestVersionID = documentStringPointer(latest)
		scope.documents = append(scope.documents, r)
	}
	return scope, rows.Err()
}

// Only the store records line mappings. Legacy replies have no history
// for this field, so undo leaves their existing mappings alone.
type savedChatEdit struct {
	DocumentEdit
	Lines *chatLineHistory `json:"lineHistory,omitempty"`
}

type chatLineHistory struct {
	Before *[]domain.DocumentUnitServes `json:"before"`
	After  *[]domain.DocumentUnitServes `json:"after"`
}

func validChatLines(raw []byte) bool {
	var pair domain.JSONObject
	if json.Unmarshal(raw, &pair) != nil || len(pair) != 2 {
		return false
	}
	for _, key := range []string{"before", "after"} {
		data := pair[key]
		if string(data) == "null" {
			continue
		}
		var lines []domain.JSONObject
		if json.Unmarshal(data, &lines) != nil {
			return false
		}
		for _, line := range lines {
			requirements, ok := decodeSnapshotSchemaJSON(line["requirements"])
			if len(line) != 2 || len(line["line"]) == 0 || line["line"][0] != '"' || !ok || !snapshotSchemaStringList(requirements) {
				return false
			}
		}
	}
	return true
}

func parseChatEdits(raw []byte) []savedChatEdit {
	var fields []domain.JSONObject
	var edits []savedChatEdit
	if len(raw) > 1<<20 || json.Unmarshal(raw, &fields) != nil || len(fields) == 0 || len(fields) > 500 || json.Unmarshal(raw, &edits) != nil {
		return nil
	}
	seen := map[refinedReference]bool{}
	for i, e := range edits {
		ref := refinedReference{Document: e.Document, UnitID: e.UnitID}
		limit := 10000
		if e.Document == domain.DocumentKindEmail && e.UnitID == "body" {
			limit = 20000
		}
		if _, err := domain.ParseDocumentKind(string(e.Document)); err != nil || seen[ref] || !validStoredID(e.UnitID, 200) || !validBasicText(e.PreviousText, limit) {
			return nil
		}
		seen[ref] = true
		for _, key := range []string{"document", "unitId", "text", "previousText"} {
			if v := fields[i][key]; len(v) == 0 || v[0] != '"' {
				return nil
			}
		}
		for key, v := range fields[i] {
			switch key {
			case "document", "unitId", "text", "previousText":
			case "lineHistory":
				if !validChatLines(v) {
					return nil
				}
			case "previousUnverified", "unverified", "serves":
				value, ok := decodeSnapshotSchemaJSON(v)
				if !ok || !snapshotSchemaStringList(value) {
					return nil
				}
			default:
				return nil
			}
		}
	}
	return edits
}

const chatColumns = `c.id,c.role,c.text,COALESCE(c."targetUnit",''),c."createdAt",c.undone,
	CASE WHEN length(CAST(c.edits AS TEXT))<=1048576 THEN c.edits END,c."previousTone",
	EXISTS(SELECT 1 FROM "ChatMessage" later WHERE later."applicationId"=c."applicationId" AND later.id<>c.id
		AND later."previousTone" IS NOT NULL AND later.undone=false AND later."createdAt">=c."createdAt")`

func (scope chatScope) message(row interface{ Scan(...any) error }, writable bool) (ChatMessage, []savedChatEdit, error) {
	var m ChatMessage
	var stamp timestamp
	var raw jsonColumn
	var previous sql.NullString
	var laterTone bool
	if err := row.Scan(&m.ID, &m.Role, &m.Text, &m.Target, &stamp, &m.Undone, &raw, &previous, &laterTone); err != nil {
		return m, nil, notFoundOrWrap("message", err)
	}
	m.CreatedAt = stamp.Time.UTC()
	if !writable || m.Role != "AI" || m.Undone || !raw.Valid || previous.Valid && (laterTone || !validDocumentTone(previous.String)) {
		return m, nil, nil
	}
	edits := parseChatEdits(raw.Raw)
	if edits == nil {
		return m, nil, nil
	}
	for _, edit := range edits {
		if !slices.Contains(m.Documents, edit.Document) {
			m.Documents = append(m.Documents, edit.Document)
		}
	}
	if previous.Valid {
		m.PreviousTone = previous.String
		m.Tone = scope.tone
	}
	// Bind the confirmation to the complete reply, pairing and all current
	// document heads, including documents without a retained baseline.
	binding, err := json.Marshal([]any{scope.token, scope.profile, scope.app, scope.updated.Time, scope.tone, scope.documents, m, edits})
	if err != nil {
		return m, nil, err
	}
	m.UndoRevision = auth.HashToken("chat-undo:" + string(binding))
	return m, edits, nil
}

func (s *Store) DocumentMessages(ctx context.Context, token, profile, app, before string, now time.Time, writable bool) (DocumentChat, error) {
	var result DocumentChat
	err := s.inApplicationTransaction(ctx, func(tx *sql.Tx) error {
		result = DocumentChat{Items: []ChatMessage{}}
		scope, err := s.chatScopeTx(ctx, tx, token, profile, app, now, false)
		if err != nil {
			return err
		}
		query := `SELECT ` + chatColumns + ` FROM "ChatMessage" c WHERE c."applicationId"=?`
		args := []any{app}
		if before != "" {
			query += ` AND (c."createdAt",c.id)<(SELECT "createdAt",id FROM "ChatMessage" WHERE id=? AND "applicationId"=?)`
			args = append(args, before, app)
		}
		rows, err := tx.QueryContext(ctx, s.rebind(query+` ORDER BY c."createdAt" DESC,c.id DESC LIMIT 51`), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		size := 0
		for rows.Next() {
			if len(result.Items) == 50 || size >= 1<<20 {
				result.Before = result.Items[len(result.Items)-1].ID
				break
			}
			m, _, err := scope.message(rows, writable)
			if err != nil {
				return err
			}
			size += len(m.Text) + len(m.Target)
			if size > 2<<20 {
				return ErrConflict
			}
			result.Items = append(result.Items, m)
		}
		return rows.Err()
	})
	return result, err
}

func (s *Store) UndoMessage(ctx context.Context, token, profile, app, key, message, revision string, now time.Time) (bool, error) {
	binding, operation, err := writeReceipt(token, profile, app, key, "undoMessage", []string{message, revision})
	if err != nil {
		return false, err
	}
	var replay bool
	emailReply := strings.HasPrefix(message, emailReplyPrefix)
	setReply := strings.HasPrefix(message, setReplyPrefix)
	// Legacy IDs do not identify the affected documents until after the
	// snapshot. They can include email edits alongside a letter or résumé.
	err = s.applicationTransactionWithLocks(ctx, s.lockEmailWriters, func(tx *sql.Tx) error {
		scope, err := s.chatScopeTx(ctx, tx, token, profile, app, now, true)
		if err != nil {
			return err
		}
		replay, err = s.bindMobileReceipt(ctx, tx, token, binding, operation, app, now)
		if err != nil || replay {
			return err
		}
		query := `SELECT ` + chatColumns + ` FROM "ChatMessage" c WHERE c.id=? AND c."applicationId"=? AND c.role='AI'`
		if s.dialect == DialectPostgres {
			query += " FOR UPDATE OF c"
		}
		m, edits, err := scope.message(tx.QueryRowContext(ctx, s.rebind(query), message, app), true)
		if err != nil {
			return err
		}
		if edits == nil || revision != m.UndoRevision {
			return ErrConflict
		}
		if emailReply || setReply {
			if err := s.checkEmailDraft(ctx, tx, domain.DocumentJobScope{ApplicationID: app, ProfileID: profile}); err != nil {
				return err
			}
			for _, edit := range edits {
				if setReply && !setUnit(edit.Document, edit.UnitID) ||
					emailReply && edit.Document != domain.DocumentKindEmail ||
					edit.Document == domain.DocumentKindEmail && !validEmailEdit(edit.UnitID, edit.PreviousText) {
					return ErrConflict
				}
			}
		}
		writes := make([]documentWrite, 0, len(m.Documents))
		baseline := now.Truncate(time.Millisecond)
		for _, request := range scope.documents {
			if !slices.Contains(m.Documents, request.Kind) {
				continue
			}
			w := documentWrite{s: s, tx: tx, ctx: ctx, request: request, now: now}
			if err := w.lockTarget(token); err != nil {
				return err
			}
			if err := w.checkRevision(); err != nil {
				return err
			}
			if err := w.beginDraftParts(); err != nil {
				return err
			}
			for _, edit := range edits {
				if edit.Document != request.Kind {
					continue
				}
				i := slices.IndexFunc(w.units, func(u domain.DocumentUnit) bool { return u.ID == edit.UnitID })
				if i < 0 || w.units[i].Text != edit.Text || !reflect.DeepEqual(w.units[i].Unverified, edit.Unverified) {
					return ErrConflict
				}
				unit := &w.units[i]
				if edit.Lines != nil {
					if !reflect.DeepEqual(unit.Serves, edit.Lines.After) {
						return ErrConflict
					}
					unit.Serves = edit.Lines.Before
				}
				unit.Text, unit.Unverified = edit.PreviousText, edit.PreviousUnverified
			}
			if w.versionTime.After(baseline) {
				baseline = w.versionTime
			}
			writes = append(writes, w)
		}
		if len(writes) != len(m.Documents) {
			return ErrConflict
		}
		for i := range writes {
			w := &writes[i]
			w.versionTime = baseline
			if err := w.finish(domain.VersionCauseUndone, "", w.state(), true, false); err != nil {
				return err
			}
		}
		if m.PreviousTone != "" && m.PreviousTone != scope.tone {
			if err := oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "Application" SET tone=?,"updatedAt"=? WHERE id=? AND tone=?`), m.PreviousTone, timestampArg(s.dialect, nextEntryRevision(now, scope.updated.Time)), app, scope.tone)); err != nil {
				return err
			}
		}
		return oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "ChatMessage" SET undone=true WHERE id=? AND "applicationId"=? AND undone=false`), message, app))
	})
	return replay && err == nil, err
}
