package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/secret"
)

// Rotation and disclosure are separate: retrying a rotation never reveals
// either the previous key or the current one. Only the review is receipted.
func (s *Store) WebhookKey(ctx context.Context, session, key, master string, review domain.WebhookReview, rotate bool, now time.Time) (string, bool, error) {
	if !review.Confirm || !validChannelID(review.ID) || rotate != (key != "") {
		return "", false, ErrValidation
	}
	var command any
	if rotate {
		command = review
	}
	var result string
	replay, err := s.browserSettingsTx(ctx, session, key, "rotateWebhookKey", command, now, func(tx *sql.Tx) error {
		query := channelQuery + ` WHERE id=? AND type='WEBHOOK'`
		if !rotate && s.dialect == DialectPostgres {
			query += ` FOR SHARE NOWAIT`
		}
		c, _, err := scanChannel(tx.QueryRowContext(ctx, s.rebind(query), review.ID), domain.NotificationEvents())
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return emailLockError(err)
		}
		if c.Revision != review.Revision {
			return ErrConflict
		}
		if rotate {
			if err := s.checkNotificationDispatch(ctx, tx, c.ID); err != nil {
				return err
			}
			envelope, err := secret.NewWebhookEnvelope(master)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "NotificationChannel" SET "secretEnc"=?,"updatedAt"=? WHERE id=? AND type='WEBHOOK'`), envelope, timestampArg(s.dialect, now), c.ID)
			return err
		}
		var stored sql.NullString
		if err := tx.QueryRowContext(ctx, s.rebind(`SELECT "secretEnc" FROM "NotificationChannel" WHERE id=? AND type='WEBHOOK'`), c.ID).Scan(&stored); err != nil {
			return err
		}
		result, err = secret.ReadWebhookKey(stored.String, master)
		if err != nil {
			return ErrConflict
		}
		return nil
	})
	if err != nil {
		return "", false, err
	}
	return result, replay, nil
}
