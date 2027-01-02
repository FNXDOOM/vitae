//go:build integration

package store_test

import (
	"context"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/notification"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestNotificationDelivery(t *testing.T) {
	e := storetest.New(t)
	ctx, release, err := e.Store.AcquireWorkerLease(t.Context(), "notification")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	const body = `{"event":"documents.written","title":"Documents written","text":"For Engineer.","link":null,"at":"2026-01-01T00:00:00.000Z","data":{"applicationId":"fixture","title":"Engineer","company":"","resume":true,"letter":false}}`
	at := e.Now.Format(time.RFC3339)
	e.Exec(`INSERT INTO "NotificationChannel"(id,name,type,config,"failuresInARow","updatedAt") VALUES ('alerts','Alerts','NTFY','{"server":"https://notify.invalid","topic":"fixture"}',9,?)`, at)
	insert := func(id, status string) {
		e.Exec(`INSERT INTO "NotificationDelivery"(id,"channelId",event,message,status,"nextAt","updatedAt") VALUES (?,'alerts','documents.written',?,?,?,?)`, id, body, status, at, at)
	}
	dispatch := func(now time.Time, outcome string) {
		t.Helper()
		calls := 0
		handled, err := e.Store.DeliverNotification(ctx, "fixture", map[string]bool{"NTFY=https://notify.invalid": true}, func(_ context.Context, target notification.Target, m notification.Message) string {
			calls++
			if target.Topic != "fixture" || m.Event != "documents.written" {
				t.Fatal("unexpected dispatch")
			}
			return outcome
		}, now)
		if err != nil || handled != (outcome != "") || calls > 1 || (calls == 1) != handled {
			t.Fatal(now, outcome, handled, calls, err)
		}
	}
	check := func(status string, attempts, failures int, paused bool, reason string) {
		t.Helper()
		var state, msg string
		var tries, n int
		var stopped, sent bool
		err := e.DB.QueryRow(`SELECT d.status,d.attempts,c."failuresInARow",c."pausedAt" IS NOT NULL,d."sentAt" IS NOT NULL,COALESCE(d.error,'')
			FROM "NotificationDelivery" d JOIN "NotificationChannel" c ON c.id=d."channelId" WHERE d.id='current'`).Scan(&state, &tries, &n, &stopped, &sent, &msg)
		if err != nil || state != status || tries != attempts || n != failures || stopped != paused || sent != (status == "SENT") || msg != reason {
			t.Fatal("unexpected delivery state", state, tries, n, stopped, sent, err)
		}
	}
	insert("legacy", "SENDING")
	dispatch(e.Now, "")
	insert("current", "PENDING")
	now := e.Now
	const rejected = "Delivery was not accepted. Check the destination and credentials."
	for i, minutes := range []int{1, 5, 30} {
		dispatch(now, "FAILED")
		check("PENDING", i+1, 9, false, rejected)
		now = now.Add(time.Duration(minutes) * time.Minute)
		dispatch(now.Add(-time.Millisecond), "")
	}
	dispatch(now, "FAILED")
	check("FAILED", 4, 10, true, rejected)
	e.Exec(`UPDATE "NotificationDelivery" SET id='terminal' WHERE id='current'`)
	insert("current", "PENDING")
	dispatch(now, "")
	e.Exec(`UPDATE "NotificationChannel" SET "pausedAt"=NULL,"failuresInARow"=3`)
	dispatch(now, "SENT")
	check("SENT", 1, 0, false, "")
	e.Exec(`UPDATE "NotificationDelivery" SET id='sent' WHERE id='current'`)
	e.Exec(`UPDATE "NotificationChannel" SET "failuresInARow"=3`)
	insert("current", "PENDING")
	dispatch(now, "UNKNOWN")
	check("FAILED", 1, 3, false, "Delivery outcome unknown. Check the receiver before sending again.")
	e.Exec(`UPDATE "NotificationDelivery" SET "updatedAt"=? WHERE id='current'`, time.Now().UTC().Add(-time.Hour).Format(time.RFC3339))
	dispatch(now.Add(24*time.Hour), "")
	var untouched int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "NotificationDelivery" WHERE id='legacy' AND status='SENDING' AND attempts=0`).Scan(&untouched); err != nil || untouched != 1 {
		t.Fatal("legacy reservation changed", err)
	}
}
