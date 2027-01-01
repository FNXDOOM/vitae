package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/notification"
	"github.com/FNXDOOM/vitae/backend/internal/secret"
)

type SendNotification func(context.Context, notification.Target, notification.Message) string

// The reservation survives request cancellation. A crash must never leave a
// SENDING delivery that the legacy recovery timer could turn into a new send.
// Release the edit guard after one minute, retaining the receipt indefinitely.
func (s *Store) checkNotificationTest(ctx context.Context, tx *sql.Tx, id string) error {
	fresh := `julianday("createdAt") >= julianday('now','-1 minute')`
	if s.dialect == DialectPostgres {
		fresh = `"createdAt" >= (clock_timestamp() AT TIME ZONE 'UTC') - interval '1 minute'`
	}
	var busy bool
	if err := tx.QueryRowContext(ctx, s.rebind(`SELECT EXISTS(SELECT 1 FROM "MobileRequest" WHERE "resourceId"=? AND operation LIKE 'notification-test:%' AND `+fresh+`)`), "testing:"+id).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrConflict
	}
	return nil
}

func testTarget(kind, raw string, encrypted sql.NullString, master string, allow map[string]bool) (notification.Target, error) {
	var t notification.Target
	if len(raw) > 32<<10 || !utf8.ValidString(raw) {
		return t, ErrConflict
	}
	actual, normalized, err := channelDestination([]byte(raw))
	if err != nil || actual != kind {
		return t, ErrConflict
	}
	var fields struct {
		URL, Server, Topic, Host, User, From, To string
		Port                                     int
	}
	if json.Unmarshal([]byte(normalized), &fields) != nil {
		return t, ErrConflict
	}
	t = notification.Target{Kind: kind, URL: fields.URL, Topic: fields.Topic, Host: fields.Host, Port: fields.Port, User: fields.User, From: fields.From, To: fields.To}
	var origin string
	if kind == "EMAIL" {
		origin = "smtp://" + net.JoinHostPort(t.Host, strconv.Itoa(t.Port))
	} else {
		if kind == "NTFY" {
			t.URL = fields.Server
		}
		u, err := url.Parse(t.URL)
		if err != nil || (kind == "NTFY" && (u.RawQuery != "" || u.ForceQuery)) {
			return t, ErrConflict
		}
		origin = "https://" + u.Host
	}
	if !allow[kind+"="+strings.ToLower(origin)] {
		return t, ErrConflict
	}
	if kind == "WEBHOOK" {
		t.Secret, err = secret.ReadWebhookKey(encrypted.String, master)
	} else if encrypted.Valid {
		t.Secret, err = secret.ReadNotificationCredential(encrypted.String, master)
	}
	if err != nil || !utf8.ValidString(t.Secret) || strings.IndexFunc(t.Secret, unicode.IsControl) >= 0 || !validBasicText(t.Secret, 1000) {
		return notification.Target{}, ErrConflict
	}
	return t, nil
}

func (s *Store) NotificationTest(ctx context.Context, session, key, master string, review domain.WebhookReview, allow map[string]bool, send SendNotification, now time.Time) (string, bool, error) {
	if !strings.HasPrefix(session, "web_") {
		return "", false, ErrUnauthorized
	}
	if !review.Confirm || !validChannelID(review.ID) || !channelRevision.MatchString(review.Revision) || key == "" || master == "" || send == nil {
		return "", false, ErrValidation
	}
	binding, op, err := writeReceipt(session, "", "", key, "notification-test", review)
	if err != nil {
		return "", false, err
	}
	guard := "testing:" + review.ID
	var target notification.Target
	var message notification.Message
	var replay bool
	status := "UNKNOWN"
	var lock transactionLocks
	if s.dialect == DialectPostgres {
		lock = func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, `LOCK TABLE "NotificationChannel","NotificationDelivery" IN SHARE ROW EXCLUSIVE MODE NOWAIT`)
			return emailLockError(err)
		}
	}
	// This transaction may restart. The transport is called only after a
	// confirmed commit and never from a transaction callback.
	err = s.applicationTransactionWithLocks(ctx, lock, func(tx *sql.Tx) error {
		replay = false
		status = "UNKNOWN"
		if err := s.requireActiveToken(ctx, tx, session, now, true); err != nil {
			return err
		}
		var prior, resource string
		err := tx.QueryRowContext(ctx, s.rebind(`SELECT operation,"resourceId" FROM "MobileRequest" WHERE "key"=? AND "tokenId"=?`), binding, session).Scan(&prior, &resource)
		if err == nil {
			if prior != op {
				return ErrConflict
			}
			replay = true
			if resource == "SENT" || resource == "FAILED" {
				status = resource
			}
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err := s.checkNotificationTest(ctx, tx, review.ID); err != nil {
			return err
		}
		k, err := auth.DeriveKey(master, "notification-channel-review")
		if err != nil {
			return err
		}
		list, _, err := channelList(ctx, tx, k)
		if err != nil {
			return err
		}
		for _, c := range list.Channels {
			if c.ID != review.ID || c.Revision != review.Revision {
				continue
			}
			var raw string
			var encrypted sql.NullString
			if err := tx.QueryRowContext(ctx, s.rebind(`SELECT config,"secretEnc" FROM "NotificationChannel" WHERE id=?`), c.ID).Scan(&raw, &encrypted); err != nil {
				return err
			}
			target, err = testTarget(c.Type, raw, encrypted, master, allow)
			if err != nil {
				return err
			}
			message = notification.Message{Event: "test", Title: "A test from Vitae", Text: "If you can read this, notifications to “" + c.Name + "” work.", At: now.UTC().Format("2006-01-02T15:04:05.000Z"), Data: map[string]bool{"test": true}}
			clock := `CURRENT_TIMESTAMP`
			if s.dialect == DialectPostgres {
				clock = `clock_timestamp() AT TIME ZONE 'UTC'`
			}
			return checkProfileInsert(tx.ExecContext(ctx, s.rebind(`INSERT INTO "MobileRequest" ("key","tokenId",operation,"resourceId","createdAt") VALUES (?,?,?,?,`+clock+`) ON CONFLICT ("key") DO NOTHING`), binding, session, op, guard))
		}
		return ErrConflict
	})
	if err != nil || replay {
		return status, replay, err
	}
	dispatch, stop := context.WithTimeout(ctx, 15*time.Second)
	defer stop()
	status = send(dispatch, target, message)
	if status != "SENT" && status != "FAILED" {
		return "UNKNOWN", false, nil
	}
	// A disconnected client must not prevent recording the provider outcome.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	err = s.inApplicationTransaction(finish, func(tx *sql.Tx) error {
		if err := checkProfileInsert(tx.ExecContext(finish, s.rebind(`UPDATE "MobileRequest" SET "resourceId"=? WHERE "key"=? AND "tokenId"=? AND operation=? AND "resourceId"=?`), status, binding, session, op, guard)); err != nil {
			return err
		}
		body, err := json.Marshal(message)
		if err != nil {
			return err
		}
		stamp := timestampArg(s.dialect, now)
		var sent, reason any
		if status == "SENT" {
			sent = stamp
		} else {
			reason = "Test message was not accepted. Check the destination and credentials."
		}
		return checkProfileInsert(tx.ExecContext(finish, s.rebind(`INSERT INTO "NotificationDelivery" (id,"channelId",event,message,status,attempts,"sentAt",error,"createdAt","updatedAt") VALUES (?,?,'test',?,?,1,?,?,?,?)`), "test_"+binding, review.ID, string(body), status, sent, reason, stamp, stamp))
	})
	if err != nil {
		return "UNKNOWN", false, nil
	}
	return status, false, nil
}
