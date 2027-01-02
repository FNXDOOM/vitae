//go:build integration

package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/notification"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestDailyReminders(t *testing.T) {
	e := storetest.New(t)
	ctx := t.Context()
	// New York changes clocks overnight. 18:00 EST today, 19:30 EDT tomorrow.
	now := time.Date(2027, 3, 13, 23, 0, 0, 0, time.UTC)
	at := func(hours int) string { return now.Add(time.Duration(hours) * time.Hour).Format(time.RFC3339) }
	e.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('browserTimeZone','America/New_York',?),('quietDays','3',?),('lastOrigin','https://private.invalid',?)`, at(0), at(0), at(0))
	e.Exec(`UPDATE "Application" SET status='INTERVIEW',role='  ',title=' Designer ',"nextInterviewAt"='2027-03-14T23:30:00Z' WHERE id='app-other'`)
	e.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-sent'`, at(-240))
	e.Exec(`INSERT INTO "StatusEvent" (id,"applicationId","from","to",at) VALUES ('event','app-sent','SENT','SCREENING',?)`, at(-120))
	for _, id := range []string{"old", "manual", "mail", "archived", "review", "midnight"} {
		e.Exec(`INSERT INTO "Application" (id,"profileId",role,title,company,status,"sentAt","createdAt","updatedAt") VALUES (?,'profile-1',?,'Fallback','  Co  ','SENT',?,?,?)`, id, id, at(-144), at(-200), at(0))
	}
	e.Exec(`UPDATE "Application" SET "contactedAt"=? WHERE id='manual'`, at(-71))
	e.Exec(`UPDATE "Application" SET "archivedAt"=? WHERE id='archived'`, at(-1))
	e.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='review'`)
	e.Exec(`UPDATE "Application" SET status='INTERVIEW',"nextInterviewAt"='2027-03-15T04:00:00Z' WHERE id='midnight'`)
	e.Exec(`INSERT INTO "EmailMessage" (id,"gmailId","threadId","applicationId",direction,"sentAt","dismissedAt",body) VALUES
		('m','g','th','mail','OUTGOING',?,NULL,'private'),('n','h','th','old','INCOMING',?,?,'private')`, at(-1), at(-1), at(0))
	for _, id := range []string{"both", "paused", "quiet", "default"} {
		events := `{"interview.tomorrow":true,"followup.due":true}`
		if id == "quiet" {
			events = `{"followup.due":true}`
		}
		if id == "default" {
			events = `{}`
		}
		e.Exec(`INSERT INTO "NotificationChannel"(id,name,type,config,events,"updatedAt") VALUES (?,?,'NTFY','{"server":"https://notify.invalid","topic":"fixture"}',?,?)`, id, id, events, at(0))
	}
	e.Exec(`UPDATE "NotificationChannel" SET "pausedAt"=? WHERE id='paused'`, at(0))
	run := func(when time.Time, want int) {
		t.Helper()
		if n, err := e.Store.QueueDailyReminders(ctx, when); err != nil || n != want {
			t.Fatal(when, n, err)
		}
	}
	run(now.Add(-time.Millisecond), 0)
	// A second scheduler can lose the write lock; it must never double enqueue.
	type result struct {
		n   int
		err error
	}
	results := make(chan result, 2)
	for range 2 {
		go func() { n, err := e.Store.QueueDailyReminders(ctx, now); results <- result{n, err} }()
	}
	a, b := <-results, <-results
	if a.n+b.n != 3 {
		t.Fatal(a, b)
	}
	run(now, 0)
	run(now.Add(-24*time.Hour), 0)
	var day string
	if err := e.DB.QueryRow(`SELECT value FROM "Setting" WHERE "key"='notificationsDay'`).Scan(&day); err != nil || day != "2027-03-13" {
		t.Fatal(day, err)
	}
	rows, err := e.DB.Query(`SELECT "channelId",event,message FROM "NotificationDelivery" WHERE status='PENDING' AND attempts=0`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]int{}
	for rows.Next() {
		var channel, event, body string
		if err := rows.Scan(&channel, &event, &body); err != nil {
			t.Fatal(err)
		}
		msg, err := notification.ParseQueued(event, []byte(body))
		if err != nil || msg.Link != nil || strings.Contains(body, "private") {
			t.Fatal("invalid reminder", err)
		}
		got[channel+event]++
		switch event {
		case "interview.tomorrow":
			if msg.Title != "Interview tomorrow at 19:30" || msg.Text != "Designer at Other Co." {
				t.Fatal(msg.Title, msg.Text)
			}
		case "followup.due":
			if msg.Text != "old at Co: 6 days\nDesign Systems Lead at Forma Studio: 5 days" {
				t.Fatal(msg.Text)
			}
		default:
			t.Fatal("unexpected event")
		}
	}
	if rows.Err() != nil || len(got) != 3 || got["bothinterview.tomorrow"] != 1 || got["bothfollowup.due"] != 1 || got["quietfollowup.due"] != 1 {
		t.Fatal(got, rows.Err())
	}
	owner, release, err := e.Store.AcquireWorkerLease(ctx, "notification")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	calls := 0
	for i := 0; i < 4; i++ {
		handled, err := e.Store.DeliverNotification(owner, "fixture", map[string]bool{"NTFY=https://notify.invalid": true}, func(context.Context, notification.Target, notification.Message) string { calls++; return "SENT" }, now)
		if err != nil || handled != (i < 3) {
			t.Fatal(i, err)
		}
	}
	if calls != 3 {
		t.Fatal(calls)
	}
	// At the next 18:00 the midnight interview is now tomorrow.
	run(now.Add(23*time.Hour), 3)
}

func TestDailyReminderRollback(t *testing.T) {
	e := storetest.New(t)
	now := e.Now.Add(7 * time.Hour)
	e.Exec(`UPDATE "Application" SET "sentAt"=? WHERE id='app-sent'`, now.Add(-7*24*time.Hour).Format(time.RFC3339))
	e.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('browserTimeZone','UTC',?),('notificationsDay','2026-12-18',?)`, now, now)
	e.Exec(`INSERT INTO "NotificationChannel"(id,name,type,config,events,"updatedAt") VALUES ('bad','Bad','NTFY','{}','{"followup.due":null}',?)`, now.Format(time.RFC3339))
	if n, err := e.Store.QueueDailyReminders(t.Context(), now); n != 0 || !errors.Is(err, store.ErrConflict) {
		t.Fatal(n, err)
	}
	var day string
	if err := e.DB.QueryRow(`SELECT value FROM "Setting" WHERE "key"='notificationsDay'`).Scan(&day); err != nil || day != "2026-12-18" {
		t.Fatal(day, err)
	}
	// An invalid second envelope must roll back the first insert and marker.
	e.Exec(`UPDATE "NotificationChannel" SET events='{"followup.due":true,"interview.tomorrow":true}'`)
	e.Exec(`UPDATE "Application" SET status='INTERVIEW',"nextInterviewAt"=? WHERE id='app-other'`, now.Add(24*time.Hour).Format(time.RFC3339))
	e.Exec(`UPDATE "Application" SET role=? WHERE id='app-sent'`, "Role\rInternal")
	if n, err := e.Store.QueueDailyReminders(t.Context(), now); n != 0 || !errors.Is(err, store.ErrConflict) {
		t.Fatal(n, err)
	}
	var count int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "NotificationDelivery"`).Scan(&count); err != nil || count != 0 {
		t.Fatal("partial insert", count, err)
	}
	e.Exec(`UPDATE "Application" SET role='2027-01-01' WHERE id='app-sent'`)
	for _, want := range []int{2, 0} {
		if n, err := e.Store.QueueDailyReminders(t.Context(), now); err != nil || n != want {
			t.Fatal(n, err)
		}
	}
	var body string
	if err := e.DB.QueryRow(`SELECT message FROM "NotificationDelivery" WHERE event='followup.due'`).Scan(&body); err != nil || !strings.Contains(body, "2027-01-01 at Forma Studio: 7 days") {
		t.Fatal("date-like role changed", err)
	}
	e.Exec(`UPDATE "Setting" SET value='Invalid/Zone' WHERE "key"='browserTimeZone'`)
	if _, err := e.Store.QueueDailyReminders(t.Context(), now.Add(24*time.Hour)); !errors.Is(err, store.ErrConflict) {
		t.Fatal("invalid time zone", err)
	}
	e.Exec(`UPDATE "Setting" SET value='UTC' WHERE "key"='browserTimeZone'`)
	e.Exec(`UPDATE "NotificationChannel" SET events='{}'`)
	if n, err := e.Store.QueueDailyReminders(t.Context(), now.Add(24*time.Hour)); n != 0 || err != nil {
		t.Fatal("empty day", n, err)
	}
	if err := e.DB.QueryRow(`SELECT value FROM "Setting" WHERE "key"='notificationsDay'`).Scan(&day); err != nil || day != "2026-12-20" {
		t.Fatal(day, err)
	}
}
