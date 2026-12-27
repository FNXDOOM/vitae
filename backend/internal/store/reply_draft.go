package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// ReplyDraft opens the latest eligible incoming message, or conditionally
// replaces only its local reply text. There is no provider or delivery step.
func (s *Store) ReplyDraft(ctx context.Context, token, profile, app string, edit *domain.ReplyEdit, now time.Time) (*domain.ReplyDraft, error) {
	var draft *domain.ReplyDraft
	err := s.inTransaction(ctx, func(tx *sql.Tx) error {
		if profile == "" || app == "" || (edit != nil && !validBasicText(edit.Body, 20000)) {
			return ErrValidation
		}
		// Serialize saves with the bridge's application lock. The conditional
		// update below also covers writers that only touch EmailMessage.
		if _, err := s.queryApplication(ctx, tx, app, profile, true); err != nil {
			return err
		}
		if err := s.requireWritableToken(ctx, tx, token, now); err != nil {
			return err
		}
		const latest = ` FROM "EmailMessage" WHERE "applicationId"=? AND direction='INCOMING'
			AND "handledAt" IS NULL AND "dismissedAt" IS NULL ORDER BY "sentAt" DESC,id DESC LIMIT 1`
		var d domain.ReplyDraft
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT id,substr(subject,1,300),substr("fromAddress",1,320),"replyDraft"`+latest), app).
			Scan(&d.EmailID, &d.Subject, &d.From, &d.Body)
		if errors.Is(err, sql.ErrNoRows) {
			if edit != nil {
				return ErrConflict
			}
			return nil
		}
		if err != nil {
			return err
		}
		d.Revision = auth.HashToken(d.Body)
		if edit == nil {
			d.Subject, _ = snapshotTruncateJSONUnits(utf16.Encode([]rune(d.Subject)), 300)
			d.From, _ = snapshotTruncateJSONUnits(utf16.Encode([]rune(d.From)), 320)
			draft = &d
			return nil
		}
		if edit.EmailID != d.EmailID || edit.Revision != d.Revision {
			return ErrConflict
		}
		result, err := tx.ExecContext(ctx, s.rebind(`UPDATE "EmailMessage" SET "replyDraft"=?
			WHERE id=? AND "applicationId"=? AND "replyDraft"=? AND direction='INCOMING'
			AND "handledAt" IS NULL AND "dismissedAt" IS NULL AND id=(SELECT id`+latest+`)`),
			edit.Body, d.EmailID, app, d.Body, app)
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
	})
	if err != nil {
		return nil, err
	}
	return draft, nil
}
