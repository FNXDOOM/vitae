package store

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
	"github.com/FNXDOOM/vitae/backend/internal/secret"
)

// Leave credentials and potentially private URLs out of receipts. Use a
// server-keyed binding so a receipt cannot verify guesses of a password.
type channelReceipt string

func channelBinding(key []byte, values ...any) (string, error) {
	mac := hmac.New(sha256.New, key)
	if err := json.NewEncoder(mac).Encode(values); err != nil {
		return "", err
	}
	return hex.EncodeToString(mac.Sum(nil)), nil
}

const channelListSQL = `SELECT c.id,c.name,c.type,c.config,c."secretEnc",c.events,c."onlyNew",c."failuresInARow",c."pausedAt",c.sort,c."createdAt",c."updatedAt",
COALESCE(d.total,0),COALESCE(d.active,0),d.latest
FROM "NotificationChannel" c LEFT JOIN (
 SELECT "channelId",COUNT(*) AS total,
 SUM(CASE WHEN status IN ('SENT','FAILED') THEN 0 ELSE 1 END) AS active,
 MAX("updatedAt") AS latest
 FROM "NotificationDelivery" GROUP BY "channelId"
) d ON d."channelId"=c.id
ORDER BY c.sort,c."createdAt",c.id LIMIT 501`

func channelList(ctx context.Context, tx *sql.Tx, bindingKey []byte) (domain.ChannelList, int, error) {
	view := domain.ChannelList{Channels: []domain.ChannelSummary{}}
	rows, err := tx.QueryContext(ctx, channelListSQL)
	if err != nil {
		return view, 0, err
	}
	defer rows.Close()
	var next int
	for rows.Next() {
		if len(view.Channels) >= 500 {
			return view, 0, ErrConflict
		}
		var channel domain.ChannelSummary
		var config, events string
		var credential sql.NullString
		var paused, latest nullTimestamp
		var created, updated timestamp
		var onlyNew bool
		var failures, sort int
		if err := rows.Scan(&channel.ID, &channel.Name, &channel.Type, &config, &credential, &events, &onlyNew, &failures, &paused, &sort, &created, &updated, &channel.Deliveries, &channel.Active, &latest); err != nil {
			return view, 0, err
		}
		if !validChannelID(channel.ID) || !utf8.ValidString(channel.Name) || documentTrim(channel.Name) == "" || !validBasicText(channel.Name, 60) ||
			strings.IndexFunc(channel.Name, unicode.IsControl) >= 0 || (channel.Type != "WEBHOOK" && channel.Type != "EMAIL" && channel.Type != "NTFY") {
			return view, 0, ErrConflict
		}
		channel.HasSecret = credential.Valid
		channel.Revision, err = channelBinding(bindingKey, "channel", channel, []byte(config), []byte(credential.String), []byte(events), onlyNew, failures, paused.Pointer(), sort, created.Time, updated.Time, latest.Pointer())
		if err != nil {
			return view, 0, err
		}
		view.Channels = append(view.Channels, channel)
		next = sort + 1
	}
	if err := rows.Err(); err != nil {
		return view, 0, err
	}
	view.Revision, err = channelBinding(bindingKey, "list", view.Channels)
	return view, next, err
}

func (s *Store) NotificationChannels(ctx context.Context, session, key, master string, fields domain.JSONObject, now time.Time) (domain.ChannelList, bool, error) {
	var out domain.ChannelList
	if master == "" || (fields == nil) != (key == "") {
		return out, false, ErrValidation
	}
	bindingKey, err := auth.DeriveKey(master, "notification-channel-review")
	if err != nil {
		return out, false, err
	}
	var command any
	var edit channelEdit
	if fields != nil {
		edit, err = parseChannelEdit(fields)
		if err != nil {
			return out, false, err
		}
		digest, err := channelBinding(bindingKey, "write", session, key, fields)
		if err != nil {
			return out, false, err
		}
		command = channelReceipt(digest)
	}
	replay, err := s.browserSettingsTx(ctx, session, key, "notificationChannels", command, now, func(tx *sql.Tx) error {
		view, sort, err := channelList(ctx, tx, bindingKey)
		if err != nil {
			return err
		}
		if fields == nil {
			out = view
			return nil
		}
		stamp := timestampArg(s.dialect, now)
		if edit.action == "create" {
			if view.Revision != edit.revision || len(view.Channels) >= 500 || sort > 1<<31-1 {
				return ErrConflict
			}
			id, err := randomid.New("channel_")
			if err != nil {
				return err
			}
			var encrypted any
			if edit.kind == "WEBHOOK" {
				encrypted, err = secret.NewWebhookEnvelope(master)
			} else if edit.credential == "set" {
				encrypted, err = secret.EncryptNotification(edit.value, master)
			}
			if err != nil {
				return err
			}
			return checkProfileInsert(tx.ExecContext(ctx, s.rebind(`INSERT INTO "NotificationChannel" (id,name,type,config,"secretEnc",sort,"createdAt","updatedAt") VALUES (?,?,?,?,?,?,?,?)`), id, edit.name, edit.kind, edit.config, encrypted, sort, stamp, stamp))
		}
		for _, c := range view.Channels {
			if c.ID != edit.id {
				continue
			}
			if c.Revision != edit.revision {
				return ErrConflict
			}
			if err := s.checkNotificationDispatch(ctx, tx, c.ID); err != nil {
				return err
			}
			if edit.action == "delete" {
				if c.Active != 0 {
					return ErrConflict
				}
				// Both Prisma schemas cascade completed delivery records.
				return checkProfileInsert(tx.ExecContext(ctx, s.rebind(`DELETE FROM "NotificationChannel" WHERE id=?`), c.ID))
			}
			if (edit.kind != "" && edit.kind != c.Type) || (c.Type == "WEBHOOK" && edit.credential != "keep") {
				return ErrValidation
			}
			if c.Active > 0 && (edit.config != "" || edit.credential != "keep") {
				return ErrConflict
			}
			if edit.config != "" && c.Type != "WEBHOOK" && c.HasSecret && edit.credential == "keep" {
				return ErrConflict
			}
			// Omitted configuration stays byte-for-byte intact, including
			// unknown legacy fields and HTTP destinations.
			update := `UPDATE "NotificationChannel" SET name=?,"updatedAt"=?`
			args := []any{edit.name, stamp}
			if edit.config != "" {
				update += `,config=?`
				args = append(args, edit.config)
			}
			switch edit.credential {
			case "set":
				encrypted, err := secret.EncryptNotification(edit.value, master)
				if err != nil {
					return err
				}
				update += `,"secretEnc"=?`
				args = append(args, encrypted)
			case "clear":
				update += `,"secretEnc"=NULL`
			}
			return checkProfileInsert(tx.ExecContext(ctx, s.rebind(update+` WHERE id=?`), append(args, c.ID)...))
		}
		return ErrConflict
	})
	return out, replay, err
}
