package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// The client keeps the deleted text only for Undo. The existing receipt binds
// its exact contents and timestamps to this device, application and request.
func (s *Store) changeDeletedNote(ctx context.Context, tx *sql.Tx, token, profile, app, key string, c domain.ActivityChange) error {
	if c.Created == nil || c.ItemRevision == nil {
		return ErrValidation
	}
	if c.Kind == "DELETE_NOTE" {
		var text string
		var created, updated timestamp
		err := tx.QueryRowContext(ctx, s.rebind(`DELETE FROM "Note" WHERE id=? AND "applicationId"=?
			RETURNING body,"createdAt","updatedAt"`), c.ID, app).Scan(&text, &created, &updated)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		// A mismatch rolls back both the deletion and its receipt.
		if text != c.Text || !created.Time.Equal(*c.Created) || !updated.Time.Equal(*c.ItemRevision) {
			return ErrConflict
		}
		return nil
	}
	c.Kind = "DELETE_NOTE"
	binding, expected, err := writeReceipt(token, profile, app, key, "activity", c)
	if err != nil {
		return err
	}
	var operation string
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT operation FROM "MobileRequest" WHERE "key"=? AND "tokenId"=?`), binding, token).Scan(&operation)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && operation != expected) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	id, err := randomid.New("note_")
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, s.rebind(`INSERT INTO "Note" (id,"applicationId",body,"createdAt","updatedAt") VALUES (?,?,?,?,?)`),
		id, app, c.Text, timestampArg(s.dialect, *c.Created), timestampArg(s.dialect, *c.ItemRevision))
	return err
}

// Validate the whole array before exposing an index. Keep the original JSON
// fields separately so a tick cannot erase data added by a newer web client.
func parsePrep(raw []byte) ([]domain.PrepItem, []map[string]json.RawMessage) {
	var rows []map[string]json.RawMessage
	if len(raw) == 0 || len(raw) > 64<<10 || json.Unmarshal(raw, &rows) != nil || len(rows) > domain.MaxPrepItems {
		return nil, nil
	}
	items := make([]domain.PrepItem, len(rows))
	for i, row := range rows {
		item := &items[i]
		if snapshotRawNull(row["text"]) || json.Unmarshal(row["text"], &item.Text) != nil {
			return nil, nil
		}
		if why, ok := row["why"]; ok && (snapshotRawNull(why) || json.Unmarshal(why, &item.Why) != nil) {
			return nil, nil
		}
		if done, ok := row["done"]; ok && (snapshotRawNull(done) || json.Unmarshal(done, &item.Done) != nil) {
			return nil, nil
		}
		if at, ok := row["doneAt"]; ok && json.Unmarshal(at, &item.DoneAt) != nil {
			return nil, nil
		}
	}
	return items, rows
}

func (s *Store) tickPrep(ctx context.Context, tx *sql.Tx, app string, c domain.ActivityChange, now time.Time) error {
	if c.Index == nil || *c.Index < 0 || c.Done == nil || c.ItemRevision == nil {
		return ErrValidation
	}
	const where = ` WHERE id=? AND "applicationId"=?`
	query := `SELECT prep,"updatedAt" FROM "Interview"` + where
	if s.dialect == DialectPostgres {
		query += ` FOR UPDATE`
	}
	var raw []byte
	var current timestamp
	err := tx.QueryRowContext(ctx, s.rebind(query), c.ID, app).Scan(&raw, &current)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrConflict
	}
	if err != nil {
		return err
	}
	_, rows := parsePrep(raw)
	if !current.Time.Equal(*c.ItemRevision) || *c.Index >= len(rows) {
		return ErrConflict
	}
	stamp := now.UTC().Truncate(time.Millisecond)
	item := rows[*c.Index]
	item["done"], item["doneAt"] = json.RawMessage("false"), json.RawMessage("null")
	if *c.Done {
		item["done"] = json.RawMessage("true")
		item["doneAt"] = json.RawMessage(stamp.Format(`"2006-01-02T15:04:05.000Z"`))
	}
	encoded, err := json.Marshal(rows)
	if err != nil {
		return err
	}
	if len(encoded) > 64<<10 {
		return ErrConflict
	}
	if !stamp.After(current.Time) {
		stamp = current.Time.Add(time.Millisecond)
	}
	_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "Interview" SET prep=`+s.jsonPlaceholder()+`,"updatedAt"=?`+where),
		string(encoded), timestampArg(s.dialect, stamp), c.ID, app)
	return err
}
