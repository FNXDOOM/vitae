package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // IANA browser zones on standalone Windows installations.

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/notification"
	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

const interviewEvent = "interview.tomorrow"
const followupEvent = "followup.due"

type quietApplication struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Company string `json:"company"`
	Days    int    `json:"days"`
}

// QueueDailyReminders never performs network I/O. The legacy day marker and
// every channel's pending rows commit together, including on an empty day.
func (s *Store) QueueDailyReminders(ctx context.Context, now time.Time) (int, error) {
	var queued int
	lock := func(ctx context.Context, tx *sql.Tx) error {
		if s.dialect != DialectPostgres {
			return nil
		}
		_, err := tx.ExecContext(ctx, `LOCK TABLE "Setting","NotificationChannel","NotificationDelivery" IN SHARE ROW EXCLUSIVE MODE NOWAIT`)
		return emailLockError(err)
	}
	err := s.applicationTransactionWithLocks(ctx, lock, func(tx *sql.Tx) error {
		queued = 0
		var zone, day, threshold string
		// Prefix text that must stay literal: SQLite's _texttotime can
		// otherwise turn a calendar day into an RFC3339 instant on scan.
		err := tx.QueryRowContext(ctx, `SELECT
			':' || COALESCE((SELECT value FROM "Setting" WHERE "key"='browserTimeZone'),''),
			':' || COALESCE((SELECT value FROM "Setting" WHERE "key"='notificationsDay'),''),
			COALESCE((SELECT value FROM "Setting" WHERE "key"='quietDays'),'7')`).Scan(&zone, &day, &threshold)
		if err != nil {
			return err
		}
		zone, day = zone[1:], day[1:]
		loc := time.Local
		if zone != "" {
			if zone == "Local" || len(zone) > 128 {
				return ErrConflict
			}
			loc, err = time.LoadLocation(zone)
			if err != nil {
				return ErrConflict
			}
		}
		local := now.In(loc)
		today := local.Format(time.DateOnly)
		if local.Hour() < 18 {
			return nil
		}
		if day != "" {
			if _, err := time.Parse(time.DateOnly, day); err != nil {
				return ErrConflict
			}
			if day >= today {
				return nil
			}
		}
		days, err := strconv.Atoi(strings.TrimSpace(threshold))
		if err != nil || days < 1 || days > 60 {
			days = 7
		}
		stamp := timestampArg(s.dialect, now)
		if err := oneRow(tx.ExecContext(ctx, s.rebind(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('notificationsDay',?,?)
			ON CONFLICT ("key") DO UPDATE SET value=excluded.value,"updatedAt"=excluded."updatedAt"
			WHERE "Setting".value<excluded.value`), today, stamp)); err != nil {
			return err
		}
		channels, err := reminderChannels(ctx, tx)
		if err != nil || len(channels) == 0 {
			return err
		}
		messages, err := s.reminderMessages(ctx, tx, local, days, len(channels[interviewEvent]) > 0, len(channels[followupEvent]) > 0)
		if err != nil {
			return err
		}
		totalBytes := 0
		for _, msg := range messages {
			msg.At = now.UTC().Format("2006-01-02T15:04:05.000Z")
			body, err := json.Marshal(msg)
			if err != nil {
				return err
			}
			if _, err := notification.ParseQueued(msg.Event, body); err != nil {
				return ErrConflict
			}
			for _, channel := range channels[msg.Event] {
				totalBytes += len(body)
				if queued >= 1000 || totalBytes > 8<<20 {
					return ErrConflict
				}
				id, err := randomid.New("reminder_")
				if err != nil {
					return err
				}
				var stored string
				err = tx.QueryRowContext(ctx, s.rebind(`INSERT INTO "NotificationDelivery" (id,"channelId",event,message,"nextAt","createdAt","updatedAt")
					VALUES (?,?,?,?,?,?,?) RETURNING CAST(message AS TEXT)`), id, channel, msg.Event, string(body), stamp, stamp, stamp).Scan(&stored)
				if err != nil {
					return err
				}
				if len(stored) > 1<<20 {
					return ErrConflict
				}
				queued++
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return queued, nil
}

func reminderChannels(ctx context.Context, tx *sql.Tx) (map[string][]string, error) {
	rows, err := tx.QueryContext(ctx, channelQuery+` WHERE "pausedAt" IS NULL ORDER BY sort,"createdAt",id LIMIT 501`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]string{}
	events := domain.NotificationEvents()
	for n := 0; rows.Next(); n++ {
		if n >= 500 {
			return nil, ErrConflict
		}
		c, _, err := scanChannel(rows, events)
		if err != nil {
			return nil, err
		}
		for _, key := range []string{interviewEvent, followupEvent} {
			if c.Events[key] {
				out[key] = append(out[key], c.ID)
			}
		}
	}
	return out, rows.Err()
}

func (s *Store) reminderMessages(ctx context.Context, tx *sql.Tx, local time.Time, days int, interviews, followups bool) ([]notification.Message, error) {
	eventAt, _ := s.retentionTime(`e.at`, local)
	mailAt, _ := s.retentionTime(`m."sentAt"`, local)
	rows, err := tx.QueryContext(ctx, s.rebind(`SELECT ':'||a.id,a.status,':'||a.role,':'||a.title,':'||a.company,a."nextInterviewAt",a."updatedAt",a."sentAt",a."contactedAt",
		(SELECT MAX(`+eventAt+`) FROM "StatusEvent" e WHERE e."applicationId"=a.id),
		(SELECT MAX(`+mailAt+`) FROM "EmailMessage" m WHERE m."applicationId"=a.id AND m."dismissedAt" IS NULL)
		FROM "Application" a WHERE a."archivedAt" IS NULL AND a."awaitingReview"=false
		AND ((? AND a.status='INTERVIEW' AND a."nextInterviewAt" IS NOT NULL) OR (? AND a.status IN ('SENT','SCREENING')))
		ORDER BY a.id LIMIT 10001`), interviews, followups)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tomorrow := local.AddDate(0, 0, 1).Format(time.DateOnly)
	var messages []notification.Message
	var quiet []quietApplication
	size := 0
	for n := 0; rows.Next(); n++ {
		if n >= 10000 {
			return nil, ErrConflict
		}
		var id, status, role, title, company string
		var updated timestamp
		var interview, sent, contact, event, mail nullTimestamp
		if err := rows.Scan(&id, &status, &role, &title, &company, &interview, &updated, &sent, &contact, &event, &mail); err != nil {
			return nil, err
		}
		id, role, title, company = id[1:], role[1:], title[1:], company[1:]
		role, company = documentTrim(role), documentTrim(company)
		if role == "" {
			role = documentTrim(title)
		}
		if role == "" {
			role = "Untitled application"
		}
		size += len(id) + len(role) + len(company)
		if size > 8<<20 {
			return nil, ErrConflict
		}
		if status == "INTERVIEW" {
			at := interview.Time.In(local.Location())
			if at.Format(time.DateOnly) != tomorrow {
				continue
			}
			clock := at.Format("15:04")
			messages = append(messages, notification.Message{Event: interviewEvent, Title: "Interview tomorrow at " + clock, Text: reminderName(role, company) + ".",
				Data: map[string]string{"applicationId": id, "title": role, "company": company, "time": clock}})
			continue
		}
		row := domain.DashboardRow{Event: event.Time, Sent: sent.Time, Updated: updated.Time, Contact: contact.Time, Mail: mail.Time}
		elapsed := int(local.Sub(row.QuietSince()) / (24 * time.Hour))
		if elapsed >= days {
			quiet = append(quiet, quietApplication{id, role, company, elapsed})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(quiet) > 0 {
		sort.SliceStable(quiet, func(i, j int) bool { return quiet[i].Days > quiet[j].Days })
		title := fmt.Sprintf("%d applications have had no news for a while", len(quiet))
		if len(quiet) == 1 {
			title = "1 application has had no news for a while"
		}
		lines := make([]string, len(quiet))
		for i, q := range quiet {
			unit := "days"
			if q.Days == 1 {
				unit = "day"
			}
			lines[i] = fmt.Sprintf("%s: %d %s", reminderName(q.Title, q.Company), q.Days, unit)
		}
		messages = append(messages, notification.Message{Event: followupEvent, Title: title, Text: strings.Join(lines, "\n"), Data: map[string][]quietApplication{"applications": quiet}})
	}
	return messages, nil
}

func reminderName(title, company string) string {
	if company != "" {
		return title + " at " + company
	}
	return title
}
