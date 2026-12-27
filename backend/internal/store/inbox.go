package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// SavedMailHeaders reads only local metadata. An empty application selects
// the profile's unanswered inbox; a specific application includes both directions.
func (s *Store) SavedMailHeaders(ctx context.Context, token, profile, app string, now time.Time) ([]domain.SavedMailHeader, error) {
	items := make([]domain.SavedMailHeader, 0, 20)
	err := s.inTransaction(ctx, func(tx *sql.Tx) error {
		const active = `a."profileId"=? AND a."archivedAt" IS NULL AND a."awaitingReview"=false`
		if app != "" {
			lock := ""
			if s.dialect == DialectPostgres {
				lock = " FOR SHARE"
			}
			var id string
			if err := tx.QueryRowContext(ctx, s.rebind(`SELECT a.id FROM "Application" a WHERE `+active+` AND a.id=?`+lock), profile, app).Scan(&id); err != nil {
				return notFoundOrWrap("application", err)
			}
		}
		query := `SELECT a.id,m.direction,substr(m.subject,1,300),m."sentAt"
			FROM "EmailMessage" m JOIN "Application" a ON a.id=m."applicationId"
			WHERE ` + active + ` AND m."dismissedAt" IS NULL`
		args := []any{profile}
		if app == "" {
			query += ` AND m.direction='INCOMING' AND m."handledAt" IS NULL`
		} else {
			query += ` AND a.id=?`
			args = append(args, app)
		}
		rows, err := tx.QueryContext(ctx, s.rebind(query+` ORDER BY m."sentAt" DESC,m.id DESC LIMIT 20`), args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item domain.SavedMailHeader
			var sent timestamp
			if err := rows.Scan(&item.ApplicationID, &item.Direction, &item.Subject, &sent); err != nil {
				return err
			}
			item.SentAt = sent.Time.UTC()
			if app == "" {
				item.Direction = ""
			} else {
				if item.Direction != "INCOMING" && item.Direction != "OUTGOING" {
					return ErrConflict
				}
				item.ApplicationID = ""
				// The original conversation uses JS slice; the inbox counts code points.
				item.Subject, _ = snapshotTruncateJSONUnits(utf16.Encode([]rune(item.Subject)), 300)
			}
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		return s.requireActiveToken(ctx, tx, token, now, false)
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

const messageSelect = `SELECT m.id,COALESCE(m."applicationId",''),m."threadId",m."gmailId",m."fromAddress",m.subject,m.body,m."sentAt",m."handledAt",m."replyDraft"
 FROM "EmailMessage" m WHERE m."dismissedAt" IS NULL AND m.direction='INCOMING'`

func scanInbox(row rowScanner) (domain.InboxMessage, string, error) {
	var m domain.InboxMessage
	var thread, gmail, draft string
	var sent, handled nullTimestamp
	if err := row.Scan(&m.ID, &m.ApplicationID, &thread, &gmail, &m.From, &m.Subject, &m.Body, &sent, &handled, &draft); err != nil {
		return m, "", err
	}
	m.Handled = handled.Valid
	m.SentAt = sent.Time
	raw, err := json.Marshal([]any{m, thread, gmail, handled.Pointer(), draft})
	if err != nil {
		return m, "", err
	}
	m.Revision = auth.HashToken(string(raw))
	for field, limit := range map[*string]int{&m.Body: 20000, &m.From: 320, &m.Subject: 1000} {
		if r := []rune(*field); len(r) > limit {
			*field = string(r[:limit]) + "…"
		}
	}
	return m, thread, nil
}

func (s *Store) InboxMessages(ctx context.Context, token, profile, after string, unlinked bool, now time.Time) ([]domain.InboxMessage, error) {
	var items []domain.InboxMessage
	err := s.inTransaction(ctx, func(tx *sql.Tx) error {
		// Message bodies, including the shared queue, require write access.
		if err := s.requireWritableToken(ctx, tx, token, now); err != nil {
			return err
		}
		var err error
		items, err = s.inboxPage(ctx, tx, profile, after, unlinked)
		return err
	})
	if err != nil {
		return nil, err
	}
	return items, nil
}

func (s *Store) inboxPage(ctx context.Context, tx *sql.Tx, profile, after string, unlinked bool) ([]domain.InboxMessage, error) {
	query := messageSelect + ` AND EXISTS(SELECT 1 FROM "Profile" WHERE id=?)`
	args := []any{profile}
	if unlinked {
		query += ` AND m."applicationId" IS NULL`
	} else {
		query += ` AND EXISTS(SELECT 1 FROM "Application" a WHERE a.id=m."applicationId" AND a."profileId"=? AND a."archivedAt" IS NULL AND a."awaitingReview"=false)`
		args = append(args, profile)
	}
	if after != "" {
		query += ` AND m.id<?`
		args = append(args, after)
	}
	rows, err := tx.QueryContext(ctx, s.rebind(query+` ORDER BY m.id DESC LIMIT 21`), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []domain.InboxMessage{}
	for rows.Next() {
		m, _, err := scanInbox(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, m)
	}
	return items, rows.Err()
}

func (s *Store) ManageMessage(ctx context.Context, token, profile, key string, c domain.MailChange, now time.Time) (bool, error) {
	var revision time.Time
	if c.ApplicationRevision != nil {
		revision = *c.ApplicationRevision
	}
	return s.applicationWrite(ctx, token, profile, c.ApplicationID, key, "inbox", c, revision, now, func(tx *sql.Tx, a domain.Application) error {
		query := messageSelect + ` AND m.id=?`
		if s.dialect == DialectPostgres {
			query += ` FOR UPDATE`
		}
		m, thread, err := scanInbox(tx.QueryRowContext(ctx, s.rebind(query), c.ID))
		if err == sql.ErrNoRows {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if m.Revision != c.Revision || thread == "" {
			return ErrConflict
		}
		switch c.Action {
		case "DISMISS":
			if m.ApplicationID != "" || c.ApplicationID != "" {
				return ErrConflict
			}
			_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "EmailMessage" SET "dismissedAt"=?,"fromName"='', "fromAddress"='', "toAddress"='', subject='', "messageId"='',body='',kind=NULL,summary='',questions=NULL,"suggestedStatus"=NULL,"confirmedAt"=NULL,"classifiedWith"=NULL,"replyDraft"='', "replyGaps"=NULL,"draftedWith"=NULL WHERE id=?`), timestampArg(s.dialect, now), c.ID)
		case "HANDLE", "REOPEN":
			if a.ID == "" || m.ApplicationID != a.ID || m.Handled == (c.Action == "HANDLE") {
				return ErrConflict
			}
			var stamp any
			if c.Action == "HANDLE" {
				stamp = timestampArg(s.dialect, now)
			}
			_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "EmailMessage" SET "handledAt"=? WHERE id=?`), stamp, c.ID)
		case "LINK", "UNLINK", "MOVE":
			if a.ID == "" || c.Action == "LINK" && m.ApplicationID != "" || c.Action == "UNLINK" && m.ApplicationID != a.ID {
				return ErrConflict
			}
			if c.Action == "MOVE" {
				if c.SourceID == "" || m.ApplicationID != c.SourceID || a.ID == c.SourceID || c.SourceRevision == nil {
					return ErrConflict
				}
				source, e := s.queryApplication(ctx, tx, c.SourceID, profile, true)
				if e != nil {
					return e
				}
				if !source.UpdatedAt.Equal(*c.SourceRevision) {
					return ErrConflict
				}
			}
			// Refuse mixed threads and unresolved sends before changing ownership.
			var total, eligible int
			err = tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*),COUNT(CASE WHEN COALESCE("applicationId",'')=? THEN 1 END) FROM "EmailMessage" WHERE "threadId"=? AND "dismissedAt" IS NULL`), m.ApplicationID, thread).Scan(&total, &eligible)
			if err != nil {
				return err
			}
			if total != eligible || total == 0 {
				return ErrConflict
			}
			if c.Action != "LINK" {
				rows, e := tx.QueryContext(ctx, s.rebind(`SELECT "gmailId" FROM "EmailMessage" WHERE "threadId"=? AND "dismissedAt" IS NULL`), thread)
				if e != nil {
					return e
				}
				hashes := []string{}
				for rows.Next() {
					var gmail string
					if err := rows.Scan(&gmail); err != nil {
						rows.Close()
						return err
					}
					if len(hashes) >= 500 {
						rows.Close()
						return ErrConflict
					}
					hashes = append(hashes, auth.HashToken(gmail))
				}
				rows.Close()
				if err := rows.Err(); err != nil {
					return err
				}
				for _, hash := range hashes {
					var pending int
					if err := tx.QueryRowContext(ctx, s.rebind(`SELECT COUNT(*) FROM "GmailReplyDelivery" WHERE "incomingHash"=? AND "sentId" IS NULL`), hash).Scan(&pending); err != nil {
						return err
					}
					if pending != 0 {
						return ErrConflict
					}
				}
			}
			var target any
			if c.Action == "LINK" || c.Action == "MOVE" {
				target = a.ID
			}
			result, e := tx.ExecContext(ctx, s.rebind(`UPDATE "EmailMessage" SET "applicationId"=? WHERE "threadId"=? AND "dismissedAt" IS NULL AND COALESCE("applicationId",'')=?`), target, thread, m.ApplicationID)
			if e != nil {
				return e
			}
			n, e := result.RowsAffected()
			if e != nil {
				return e
			}
			if n != int64(total) {
				return ErrConflict
			}
		default:
			return ErrValidation
		}
		return err
	})
}
