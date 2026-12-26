package store

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func (w *workspace) changeStartup(c command) error {
	id := c.str("id")
	if findRow(w.items, id) == nil {
		return ErrConflict
	}
	switch c["action"] {
	case "STATUS":
		if !c.exact("id", "status") || !c.one("status", "NEW", "SAVED", "CONTACTED", "DISMISSED") {
			return ErrValidation
		}
		return w.one(`UPDATE "Startup" SET status=?,"updatedAt"=? WHERE id=?`, c["status"], w.stamp, id)
	case "NOTES":
		if !c.exact("id", "notes") || !c.text("notes", 5000) {
			return ErrValidation
		}
		return w.one(`UPDATE "Startup" SET notes=?,"updatedAt"=? WHERE id=?`, c["notes"], w.stamp, id)
	case "REMOVE":
		if !c.exact("id", "confirm") || c["confirm"] != true {
			return ErrValidation
		}
		var source, external, company, site string
		if err := w.row(`SELECT source,"externalId",company,website FROM "Startup" WHERE id=?`, id).Scan(&source, &external, &company, &site); err != nil {
			return err
		}
		keys := []string{"post:" + source + ":" + external}
		if name := foldedName(company, false); name != "" {
			keys = append(keys, "name:"+name)
		}
		if u, err := url.Parse(site); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" {
			keys = append(keys, "site:"+strings.TrimPrefix(strings.ToLower(u.Hostname()), "www."))
		}
		for _, key := range keys {
			if err := w.exec(`INSERT INTO "StartupBlock" (hash,"createdAt") VALUES (?,?) ON CONFLICT (hash) DO NOTHING`, auth.HashToken(key), w.stamp); err != nil {
				return err
			}
		}
		return w.one(`DELETE FROM "Startup" WHERE id=?`, id)
	}
	return ErrValidation
}

var numberedStatus = regexp.MustCompile(`^ev2_([0-9]{12})_[0-9a-f]{32}$`)

// A legacy tie is ambiguous if the destination repeats. Modern events
// carry a contiguous suffix position, independent of backdated timestamps.
func lastTransition(history []workspaceRow) workspaceRow {
	if len(history) == 0 {
		return nil
	}
	numbered := map[int]workspaceRow{}
	destinations := map[string]int{}
	for _, e := range history {
		destinations[e["to"].(string)]++
		if match := numberedStatus.FindStringSubmatch(e["id"].(string)); match != nil {
			pos, _ := strconv.Atoi(match[1])
			if numbered[pos] != nil {
				return nil
			}
			numbered[pos] = e
		}
	}
	if len(numbered) == 0 {
		if destinations[history[0]["to"].(string)] == 1 {
			return history[0]
		}
		return nil
	}
	for i := 0; i < len(numbered); i++ {
		if numbered[len(history)-i] == nil {
			return nil
		}
	}
	return numbered[len(history)]
}

func (w *workspace) loadApplications() error {
	var err error
	w.items, err = w.rows(`SELECT id,role,title,company,status,"archivedAt" IS NOT NULL AS bool_archived,"updatedAt" AS _stamp,"sentAt" AS _sent,"furthestStage" AS _stage FROM "Application" WHERE "profileId"=? AND NOT "awaitingReview" ORDER BY "updatedAt" DESC,id`, w.Profile)
	if err != nil {
		return err
	}
	history, err := w.rows(`SELECT e.id,e."applicationId",e."from",e."to",e.at,e."previousBoardSort",e."previousSentAt",e."previousFurthestStage" FROM "StatusEvent" e JOIN "Application" a ON a.id=e."applicationId" WHERE a."profileId"=? AND NOT a."awaitingReview" ORDER BY e.at DESC,e.id DESC`, w.Profile)
	if err != nil {
		return err
	}
	w.private = append(w.private, history)
	// Fact, document and mail writes can leave Application.updatedAt alone.
	// Include cascading rows in the revision without sending their contents.
	for _, table := range []string{"Fact", "Document", "ChatMessage", "Offer", "Interview", "KnownGap", "Note", "Job", "EmailMessage", "DocumentVersion"} {
		join := `JOIN "Application" a ON a.id=c."applicationId"`
		fields := `c."updatedAt" AS _stamp`
		switch table {
		case "ChatMessage", "KnownGap":
			fields = `c."createdAt" AS _stamp`
		case "EmailMessage":
			fields = `c."gmailId" AS _gmail,c."replyDraft" AS _draft,c."handledAt" AS _handled,c."suggestedStatus" AS _status,c."dismissedAt" AS _dismissed`
		case "DocumentVersion":
			fields = `c."createdAt" AS _stamp`
			join = `JOIN "Document" d ON d.id=c."documentId" JOIN "Application" a ON a.id=d."applicationId"`
		}
		w.private = append(w.private, table)
		if _, err := w.rows(`SELECT c.id AS _id,a.id AS _app,`+fields+` FROM "`+table+`" c `+join+` WHERE a."profileId"=? AND NOT a."awaitingReview" ORDER BY c.id`, w.Profile); err != nil {
			return err
		}
	}
	byApp := map[string][]workspaceRow{}
	for _, e := range history {
		id := e["applicationId"].(string)
		byApp[id] = append(byApp[id], e)
	}
	for _, item := range w.items {
		item["undoStatus"] = ""
		if e := lastTransition(byApp[item["id"].(string)]); e != nil && item["archived"] == false && e["to"] == item["status"] {
			item["undoStatus"] = e["from"]
			item["eventId"] = e["id"]
		}
	}
	return nil
}

func (w *workspace) changeApplication(c command) error {
	id := c.str("id")
	item := findRow(w.items, id)
	if item == nil {
		return ErrConflict
	}
	switch c["action"] {
	case "ARCHIVE":
		if !c.exact("id", "archived") || !c.boolean("archived") {
			return ErrValidation
		}
		var at any
		if c["archived"] == true {
			at = w.stamp
			if err := w.exec(`UPDATE "EmailMessage" SET "suggestedStatus"=NULL WHERE "applicationId"=? AND "suggestedStatus" IS NOT NULL`, id); err != nil {
				return err
			}
		}
		return w.one(`UPDATE "Application" SET "archivedAt"=? WHERE id=? AND "profileId"=?`, at, id, w.Profile)
	case "DELETE":
		if !c.exact("id", "confirm") || c["confirm"] != true {
			return ErrValidation
		}
		// Go cannot cancel a running Next worker or an external delivery.
		var busy int
		if err := w.row(`SELECT COUNT(*) FROM "Job" WHERE "applicationId"=? AND status IN ('RUNNING','QUEUED')`, id).Scan(&busy); err != nil {
			return err
		}
		if busy != 0 {
			return ErrConflict
		}
		mail, err := w.rows(`SELECT "gmailId" FROM "EmailMessage" WHERE "applicationId"=?`, id)
		if err != nil {
			return err
		}
		hash := auth.HashToken(id)
		incoming := map[string]bool{"application:" + hash: true, "follow-up:" + hash: true}
		for _, msg := range mail {
			incoming[auth.HashToken(msg["gmailId"].(string))] = true
		}
		pending, err := w.rows(`SELECT "incomingHash" FROM "GmailReplyDelivery" WHERE "sentId" IS NULL`)
		if err != nil {
			return err
		}
		for _, delivery := range pending {
			if incoming[delivery["incomingHash"].(string)] {
				return ErrConflict
			}
		}
		return w.one(`DELETE FROM "Application" WHERE id=? AND "profileId"=? AND COALESCE("interviewEventId",'') NOT LIKE 'pending:%'`, id, w.Profile)
	case "UNDO":
		if !c.exact("id", "confirm") || c["confirm"] != true {
			return ErrValidation
		}
		if item["undoStatus"] == "" {
			return ErrConflict
		}
		return w.undoTransition(id, item["eventId"].(string))
	}
	return ErrValidation
}

func (w *workspace) undoTransition(id, event string) error {
	current, err := w.queryApplication(w.ctx, w.tx, id, w.Profile, true)
	if err != nil {
		return err
	}
	var from, to string
	var at timestamp
	var sent nullTimestamp
	var rank sql.NullInt64
	var stage sql.NullString
	if err = w.row(`SELECT "from","to",at,"previousSentAt","previousFurthestStage","previousBoardSort" FROM "StatusEvent" WHERE id=? AND "applicationId"=?`, event, id).Scan(&from, &to, &at, &sent, &stage, &rank); err != nil {
		return err
	}
	previous := domain.StatusFields{SentAt: sent.Pointer()}
	previous.Status, err = domain.ParseStatus(from)
	if err != nil {
		return ErrConflict
	}
	if stage.Valid {
		parsed, e := domain.ParseFunnelStage(stage.String)
		if e != nil {
			return ErrConflict
		}
		previous.FurthestStage = &parsed
	}
	expected := domain.Advance(previous, current.Status, at.Time)
	if to != current.Status.String() || expected == nil || !reflect.DeepEqual(expected.Fields.FurthestStage, current.FurthestStage) || !reflect.DeepEqual(expected.Fields.SentAt, current.SentAt) {
		return ErrConflict
	}
	query := `UPDATE "Application" SET status=?,"sentAt"=?,"furthestStage"=?,"boardSort"=?,"updatedAt"=?`
	args := []any{from, nullTimestampArg(w.dialect, previous.SentAt), stage, rank, timestampArg(w.dialect, nextEntryRevision(w.now, current.UpdatedAt))}
	if !sent.Valid {
		query += `,"sentVia"=NULL`
		var frozen jsonColumn
		if err = w.row(`SELECT frozen FROM "Application" WHERE id=?`, id).Scan(&frozen); err != nil {
			return err
		}
		if frozen.Valid {
			_, edited, added, ok := readExistingSnapshot(frozen)
			if !ok {
				return ErrConflict
			}
			var copy map[string]json.RawMessage
			if json.Unmarshal(frozen.Raw, &copy) != nil {
				return ErrConflict
			}
			if string(copy["followedBase"]) == "true" {
				query += `,sections=NULL`
			}
			if len(edited)+len(added) == 0 {
				query += `,frozen=NULL`
			} else {
				kept, err := json.Marshal(map[string]any{"profile": copy["profile"], "edited": edited, "added": added})
				if err != nil {
					return err
				}
				query += `,frozen=` + w.jsonPlaceholder()
				args = append(args, string(kept))
			}
		}
	}
	if err = w.one(query+` WHERE id=?`, append(args, id)...); err != nil {
		return err
	}
	return w.one(`DELETE FROM "StatusEvent" WHERE id=? AND "applicationId"=?`, event, id)
}
