package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/notification"
)

// FAILED is terminal for the legacy minute timer. Commit this marker before
// external I/O: even a crash followed by rollback must not requeue an
// ambiguously accepted message. The Go log projects this marker as UNKNOWN.
const deliveryUnknown = "Delivery outcome unknown. Check the receiver before sending again."
const deliveryRejected = "Delivery was not accepted. Check the destination and credentials."
const deliveryInvalid = "Queued notification is invalid or no longer enabled."

type queuedDelivery struct {
	id, channel, revision string
	attempt               int
	target                notification.Target
	message               notification.Message
}

func (s *Store) notificationLocks(ctx context.Context, tx *sql.Tx) error {
	if s.dialect != DialectPostgres {
		return nil
	}
	_, err := tx.ExecContext(ctx, `LOCK TABLE "NotificationChannel","NotificationDelivery" IN SHARE ROW EXCLUSIVE MODE NOWAIT`)
	return emailLockError(err)
}

// Consider the earliest due row per channel. An unavailable destination must
// not consume its retry budget or starve other channels behind its backlog.
func (s *Store) nextNotification(ctx context.Context, tx *sql.Tx, master string, allow map[string]bool, now time.Time) (queuedDelivery, bool, error) {
	var item queuedDelivery
	due, at := s.retentionTime(`d."nextAt"`, now)
	// Leave unknown future events and legacy test rows untouched on rollback.
	events := domain.NotificationEvents()
	args := []any{at}
	for _, event := range events {
		args = append(args, event.Key)
	}
	known := `d.event IN (?` + strings.Repeat(",?", len(events)-1) + `)`
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT c.id,c.type,c.config,c."secretEnc"
		FROM "NotificationChannel" c JOIN (
			SELECT d."channelId",MIN(`+due+`) AS earliest FROM "NotificationDelivery" d
			WHERE d.status='PENDING' AND d."sentAt" IS NULL AND `+due+`<=? AND `+known+` GROUP BY d."channelId"
		) pending ON pending."channelId"=c.id WHERE c."pausedAt" IS NULL
		AND length(CAST(c.config AS TEXT))<=32768 AND COALESCE(length(c."secretEnc"),0)<=8192
		ORDER BY pending.earliest,c.id LIMIT 501`), args...)
	if err != nil {
		return item, false, err
	}
	defer rows.Close()
	type candidate struct {
		id, kind, config string
		encrypted        sql.NullString
	}
	var candidates []candidate
	for rows.Next() {
		var dest candidate
		if err := rows.Scan(&dest.id, &dest.kind, &dest.config, &dest.encrypted); err != nil {
			return item, false, err
		}
		if validChannelID(dest.id) {
			candidates = append(candidates, dest)
		}
	}
	if err := rows.Close(); err != nil {
		return item, false, err
	}
	if err := rows.Err(); err != nil {
		return item, false, err
	}
	var c domain.NotificationChannel
	for _, dest := range candidates {
		target, targetErr := notificationTarget(dest.kind, dest.config, dest.encrypted, master, allow)
		if targetErr != nil {
			continue
		}
		if err := s.checkNotificationDispatch(ctx, tx, dest.id); errors.Is(err, ErrConflict) {
			continue
		} else if err != nil {
			return item, false, err
		}
		c, _, err = scanChannel(tx.QueryRowContext(ctx, s.rebind(channelQuery+` WHERE id=?`), dest.id), events)
		if errors.Is(err, ErrConflict) {
			continue
		}
		if err != nil {
			return item, false, err
		}
		item.channel, item.target = dest.id, target
		break
	}
	if item.channel == "" {
		return item, false, nil
	}
	item.revision = c.Revision
	var event string
	var raw []byte
	err = tx.QueryRowContext(ctx, s.rebind(`SELECT d.id,d.event,d.attempts,
		CASE WHEN length(CAST(d.message AS TEXT))<=1048576 THEN CAST(d.message AS TEXT) ELSE '' END
		FROM "NotificationDelivery" d WHERE d."channelId"=? AND d.status='PENDING' AND d."sentAt" IS NULL AND `+due+`<=? AND `+known+`
		ORDER BY `+due+`,d."createdAt",d.id LIMIT 1`), append([]any{item.channel}, args...)...).Scan(&item.id, &event, &item.attempt, &raw)
	if err != nil {
		return item, false, err
	}
	item.message, err = notification.ParseQueued(event, raw)
	if err != nil || !c.Events[event] || (c.OnlyNew && event == "agent.run.finished" && !agentRunHasNews(raw)) || item.attempt < 0 || item.attempt >= 4 {
		err = oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "NotificationDelivery" SET status='FAILED',error=?,"updatedAt"=? WHERE id=? AND status='PENDING'`), deliveryInvalid, timestampArg(s.dialect, now), item.id))
		return queuedDelivery{}, true, err
	}
	item.attempt++
	clock := `CURRENT_TIMESTAMP`
	if s.dialect == DialectPostgres {
		clock = `clock_timestamp() AT TIME ZONE 'UTC'`
	}
	err = oneRow(tx.ExecContext(ctx, s.rebind(`UPDATE "NotificationDelivery" SET status='FAILED',attempts=?,error=?,"updatedAt"=`+clock+` WHERE id=? AND status='PENDING'`), item.attempt, deliveryUnknown, item.id))
	return item, true, err
}

// Recheck the current filter even if it changed after the event was queued.
// ParseQueued has already validated the complete event schema.
func agentRunHasNews(raw []byte) bool {
	var run struct {
		Data struct {
			NewCount int               `json:"newCount"`
			Failed   []json.RawMessage `json:"failed"`
		} `json:"data"`
	}
	return json.Unmarshal(raw, &run) == nil && (run.Data.NewCount > 0 || len(run.Data.Failed) > 0)
}

// DeliverNotification reserves one due delivery under the renewable database
// lease. Neither transaction callback may contact the receiver.
func (s *Store) DeliverNotification(ctx context.Context, master string, allow map[string]bool, send SendNotification, now time.Time) (bool, error) {
	lease, ok := ctx.Value(workerLeaseKey{}).(workerLease)
	if !ok || lease.queue != "notification" || master == "" || len(allow) == 0 || send == nil {
		return false, ErrValidation
	}
	dispatch, stop := context.WithTimeout(ctx, 20*time.Second)
	defer stop()
	var item queuedDelivery
	var handled bool
	err := s.applicationTransactionWithLocks(dispatch, s.notificationLocks, func(tx *sql.Tx) error {
		var err error
		item, handled, err = s.nextNotification(dispatch, tx, master, allow, now)
		return err
	})
	if err != nil || !handled || item.attempt == 0 {
		return handled, err
	}
	if err := dispatch.Err(); err != nil {
		return true, err
	}
	status := send(dispatch, item.target, item.message)
	if status != notification.StatusSent && status != notification.StatusFailed {
		return true, nil
	}
	// Cancellation can happen just after acknowledgement. Keep the owner
	// identity and require its lease to still be valid through commit.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	err = s.inApplicationTransaction(finish, func(tx *sql.Tx) error {
		query := channelQuery + ` WHERE id=?`
		if s.dialect == DialectPostgres {
			query += ` FOR UPDATE`
		}
		c, _, err := scanChannel(tx.QueryRowContext(finish, s.rebind(query), item.channel), domain.NotificationEvents())
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		stamp := timestampArg(s.dialect, now)
		result := status
		var sent, reason any
		next := stamp
		if result == notification.StatusSent {
			sent = stamp
		} else {
			reason = deliveryRejected
			if item.attempt < 4 && c.Revision == item.revision {
				result = "PENDING"
				delay := [...]time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute}
				next = timestampArg(s.dialect, now.Add(delay[item.attempt-1]))
			}
		}
		if err := oneRow(tx.ExecContext(finish, s.rebind(`UPDATE "NotificationDelivery" SET status=?,error=?,"nextAt"=?,"sentAt"=?,"updatedAt"=?
			WHERE id=? AND "channelId"=? AND status='FAILED' AND attempts=? AND error=?`),
			result, reason, next, sent, stamp, item.id, item.channel, item.attempt, deliveryUnknown)); err != nil {
			return err
		}
		if result == "PENDING" || c.Revision != item.revision {
			return nil
		}
		failures := 0
		var paused any
		if result == "FAILED" {
			failures = c.Failures + 1
			if failures >= 10 {
				paused = stamp
			}
		}
		return oneRow(tx.ExecContext(finish, s.rebind(`UPDATE "NotificationChannel" SET "failuresInARow"=?,"pausedAt"=?,"updatedAt"=? WHERE id=?`), failures, paused, stamp, item.channel))
	})
	return true, err
}
