package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func validChannelID(id string) bool {
	return documentTrim(id) != "" && validBasicText(id, 100) && utf8.ValidString(id) && !strings.ContainsRune(id, utf8.RuneError)
}

func validNotificationEdit(edit domain.NotificationEdit, events []domain.NotificationEvent) bool {
	if !edit.Confirm || !validChannelID(edit.ID) {
		return false
	}
	switch edit.Action {
	case "event":
		for _, event := range events {
			if event.Key == edit.Event {
				return edit.On != nil && edit.OnlyNew == nil
			}
		}
	case "onlyNew":
		return edit.Event == "" && edit.On == nil && edit.OnlyNew != nil
	case "resume":
		return edit.Event == "" && edit.On == nil && edit.OnlyNew == nil
	}
	return false
}

const channelQuery = `SELECT id,name,type,events,"onlyNew","failuresInARow","pausedAt","updatedAt",config,"secretEnc" FROM "NotificationChannel"`

// A destination or credential change invalidates prior confirmation even when
// the display name and preferences were left alone. Never project either value.
func scanChannel(row interface{ Scan(...any) error }, events []domain.NotificationEvent) (domain.NotificationChannel, domain.JSONObject, error) {
	var c domain.NotificationChannel
	var raw, config string
	var secret sql.NullString
	var paused nullTimestamp
	var updated timestamp
	if err := row.Scan(&c.ID, &c.Name, &c.Type, &raw, &c.OnlyNew, &c.Failures, &paused, &updated, &config, &secret); err != nil {
		return c, nil, err
	}
	if !validChannelID(c.ID) || !utf8.ValidString(c.Name) || !validBasicText(c.Name, 60) || documentTrim(c.Name) == "" ||
		(c.Type != "EMAIL" && c.Type != "WEBHOOK" && c.Type != "NTFY") || c.Failures < 0 {
		return c, nil, ErrConflict
	}
	var fields domain.JSONObject
	if len(raw) > 64<<10 || !utf8.ValidString(raw) || json.Unmarshal([]byte(raw), &fields) != nil {
		return c, nil, ErrConflict
	}
	for key := range fields {
		if strings.ContainsRune(key, utf8.RuneError) {
			return c, nil, ErrConflict
		}
	}
	c.Paused = paused.Valid
	c.Events = make(map[string]bool, len(events))
	for _, event := range events {
		on := event.Default
		if value, ok := fields[event.Key]; ok {
			if string(value) == "null" || json.Unmarshal(value, &on) != nil {
				return c, nil, ErrConflict
			}
		}
		c.Events[event.Key] = on
	}
	binding, err := json.Marshal([]any{c, raw, paused.Pointer(), updated.Time.UTC(), auth.HashToken(config), secret.Valid, auth.HashToken(secret.String)})
	if err != nil {
		return c, nil, err
	}
	c.Revision = auth.HashToken("notificationPreferences:" + string(binding))
	return c, fields, nil
}

func (s *Store) NotificationPreferences(ctx context.Context, session, key string, edit *domain.NotificationEdit, now time.Time) (domain.NotificationPreferences, bool, error) {
	out := domain.NotificationPreferences{Events: domain.NotificationEvents()}
	var command any
	if edit != nil {
		if !validNotificationEdit(*edit, out.Events) {
			return out, false, ErrValidation
		}
		command = *edit
	}
	replay, err := s.browserSettingsTx(ctx, session, key, "notificationPreferences", command, now, func(tx *sql.Tx) error {
		if edit == nil {
			out.Channels = []domain.NotificationChannel{}
			rows, err := tx.QueryContext(ctx, channelQuery+` ORDER BY sort,"createdAt",id LIMIT 501`)
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				if len(out.Channels) >= 500 {
					return ErrConflict
				}
				c, _, err := scanChannel(rows, out.Events)
				if err != nil {
					return err
				}
				out.Channels = append(out.Channels, c)
			}
			return rows.Err()
		}
		row := tx.QueryRowContext(ctx, s.rebind(channelQuery+` WHERE id=?`), edit.ID)
		c, fields, err := scanChannel(row, out.Events)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return err
		}
		if c.Revision != edit.Revision {
			return ErrConflict
		}
		if err := s.checkNotificationDispatch(ctx, tx, c.ID); err != nil {
			return err
		}
		stamp := timestampArg(s.dialect, now)
		switch edit.Action {
		case "event":
			fields[edit.Event], err = json.Marshal(*edit.On)
			if err != nil {
				return err
			}
			raw, err := json.Marshal(fields)
			if err != nil || len(raw) > 64<<10 {
				return ErrConflict
			}
			// PostgreSQL can expand JSONB when reading it back. Don't commit
			// a value that would prevent a subsequent review.
			var stored string
			err = tx.QueryRowContext(ctx, s.rebind(`UPDATE "NotificationChannel" SET events=?,"updatedAt"=? WHERE id=? RETURNING events`), string(raw), stamp, c.ID).Scan(&stored)
			if err == nil && len(stored) > 64<<10 {
				return ErrConflict
			}
			return err
		case "onlyNew":
			_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "NotificationChannel" SET "onlyNew"=?,"updatedAt"=? WHERE id=?`), *edit.OnlyNew, stamp, c.ID)
		case "resume":
			if !c.Paused {
				return ErrConflict
			}
			_, err = tx.ExecContext(ctx, s.rebind(`UPDATE "NotificationChannel" SET "pausedAt"=NULL,"failuresInARow"=0,"updatedAt"=? WHERE id=?`), stamp, c.ID)
		}
		return err
	})
	return out, replay, err
}
