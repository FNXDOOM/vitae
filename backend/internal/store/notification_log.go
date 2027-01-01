package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func validNotificationLogStatus(status string) bool {
	switch status {
	case "PENDING", "SENDING", "SENT", "FAILED":
		return true
	}
	return false
}

const notificationLogQuery = `SELECT d.event,d.status,d.attempts,d."sentAt",d."updatedAt",c.name
FROM "NotificationDelivery" d
JOIN "NotificationChannel" c ON c.id=d."channelId"
ORDER BY d."createdAt" DESC,d.id DESC
LIMIT 50`

// NotificationLog reads the latest deliveries in the same repeatable-read
// transaction as the other browser settings, without exposing messages,
// errors, destinations or secrets.
func (s *Store) NotificationLog(ctx context.Context, session string, now time.Time) (domain.NotificationLog, error) {
	out := domain.NotificationLog{Items: []domain.NotificationLogItem{}}
	_, err := s.browserSettingsTx(ctx, session, "", "notificationLog", nil, now, func(tx *sql.Tx) error {
		out.Items = []domain.NotificationLogItem{}
		rows, err := tx.QueryContext(ctx, notificationLogQuery)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var event, status, channel string
			var attempts int
			var sentAt nullTimestamp
			var updatedAt timestamp
			if err := rows.Scan(&event, &status, &attempts, &sentAt, &updatedAt, &channel); err != nil {
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return err
				}
				return ErrConflict
			}
			if !validNotificationLogStatus(status) || attempts < 0 || attempts > 1<<31-1 ||
				!utf8.ValidString(channel) || !validBasicText(channel, 60) || documentTrim(channel) == "" ||
				!utf8.ValidString(event) || strings.ContainsRune(event, 0) ||
				updatedAt.Time.IsZero() || (sentAt.Valid && sentAt.Time.IsZero()) {
				return ErrConflict
			}
			at := updatedAt.Time
			if sentAt.Valid {
				at = sentAt.Time
			}
			out.Items = append(out.Items, domain.NotificationLogItem{
				At:       at.UTC().Format("2006-01-02T15:04:05.000Z"),
				Channel:  channel,
				Event:    domain.NotificationEventLabel(event),
				Status:   status,
				Attempts: attempts,
			})
		}
		return rows.Err()
	})
	if err != nil {
		return domain.NotificationLog{}, err
	}
	return out, nil
}
