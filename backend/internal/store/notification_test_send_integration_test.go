//go:build integration

package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/notification"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestNotificationTestRecovery(t *testing.T) {
	e := storetest.New(t)
	ctx := t.Context()
	const session = "web_0123456789abcdef0123456789abcdef"
	const master = "sample-fixture"
	if err := e.Store.StartWebSession(ctx, session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.Exec(`INSERT INTO "NotificationChannel" (id,name,type,config,"updatedAt") VALUES ('fixture','Alerts','EMAIL','{"host":"smtp.invalid","port":587,"user":"","from":"from@example.invalid","to":"to@example.invalid"}',?)`, e.Now)
	view, _, err := e.Store.NotificationChannels(ctx, session, "", master, nil, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	review := domain.WebhookReview{ID: "fixture", Revision: view.Channels[0].Revision, Confirm: true}
	allowed := map[string]bool{"EMAIL=smtp://smtp.invalid:587": true}
	calls := 0
	send := func(ctx context.Context, target notification.Target, msg notification.Message) string {
		calls++
		if target.Host != "smtp.invalid" || target.Port != 587 || target.To != "to@example.invalid" || target.Secret != "" {
			t.Fatal("unexpected smtp target")
		}
		if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 15*time.Second {
			t.Fatal("unbounded test")
		}
		if calls == 1 {
			return "UNKNOWN"
		}
		// Simulate a legacy deletion after acceptance, making log insertion fail.
		e.Exec(`DELETE FROM "NotificationChannel" WHERE id='fixture'`)
		return "SENT"
	}
	attempt := func(key string, wantReplay bool, wantErr error) {
		t.Helper()
		status, replay, err := e.Store.NotificationTest(ctx, session, key, master, review, allowed, send, e.Now)
		if !errors.Is(err, wantErr) || replay != wantReplay || (err == nil && status != "UNKNOWN") {
			t.Fatal("unexpected result", status, replay, err)
		}
	}
	const key = "fixture-send-once"
	attempt(key, false, nil)
	attempt(key, true, nil)
	attempt(key+"-another", false, store.ErrConflict)
	e.Exec(`UPDATE "MobileRequest" SET "createdAt"=? WHERE operation LIKE 'notification-test:%'`, time.Now().UTC().Add(-time.Hour))
	attempt(key, true, nil)
	attempt(key+"-another", false, nil)
	attempt(key+"-another", true, nil)
	if calls != 2 {
		t.Fatal("unexpected number of dispatches", calls)
	}
	var n int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "NotificationDelivery"`).Scan(&n); err != nil || n != 0 {
		t.Fatal("unsafe retry row", n, err)
	}
}
