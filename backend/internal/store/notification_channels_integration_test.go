//go:build integration

package store_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestChannelDeliveryFence(t *testing.T) {
	e := storetest.New(t)
	ctx := t.Context()
	const session = "web_0123456789abcdef0123456789abcdef"
	const master = "fixture-master"
	if err := e.Store.StartWebSession(ctx, session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.Exec(`INSERT INTO "NotificationChannel" (id,name,type,config,"secretEnc",events,"updatedAt") VALUES ('fixture','Fixture','NTFY','{"server":"http://legacy.invalid","topic":"legacy","future":true}','old','{"future":true}',?)`, e.Now)
	review := func() domain.ChannelSummary {
		t.Helper()
		view, _, err := e.Store.NotificationChannels(ctx, session, "", master, nil, e.Now)
		if err != nil || len(view.Channels) != 1 {
			t.Fatal("missing fixture channel", err)
		}
		return view.Channels[0]
	}
	before := review()
	remove := func(c domain.ChannelSummary) (bool, error) {
		edit := domain.JSONObject{"id": json.RawMessage(`"fixture"`), "confirm": json.RawMessage(`true`), "action": json.RawMessage(`"delete"`), "revision": json.RawMessage(`"` + c.Revision + `"`)}
		_, replay, err := e.Store.NotificationChannels(ctx, session, "fixture-channel-remove", master, edit, e.Now)
		return replay, err
	}
	if !strings.HasPrefix(e.DatabaseURL(), "file:") {
		for _, table := range []string{`"NotificationChannel"`, `"NotificationDelivery"`} {
			tx, err := e.DB.BeginTx(ctx, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback()
			if _, err := tx.ExecContext(ctx, `LOCK TABLE `+table+` IN ROW EXCLUSIVE MODE`); err != nil {
				t.Fatal(err)
			}
			if _, err := remove(before); !errors.Is(err, store.ErrConflict) {
				t.Fatal("overlapping writer", table, err)
			}
			if err := tx.Rollback(); err != nil {
				t.Fatal(err)
			}
		}
	}
	e.Exec(`INSERT INTO "NotificationDelivery" (id,"channelId",event,message,status,"updatedAt") VALUES ('first','fixture','test','{}','SENDING',?)`, e.Now)
	pending := review()
	if pending.Active != 1 || pending.Deliveries != 1 {
		t.Fatal("active delivery missing")
	}
	if _, err := remove(pending); !errors.Is(err, store.ErrConflict) {
		t.Fatal("removed in-flight delivery", err)
	}
	e.Exec(`UPDATE "NotificationDelivery" SET status='SENT' WHERE id='first'`)
	if _, err := remove(before); !errors.Is(err, store.ErrConflict) {
		t.Fatal("stale delivery count", err)
	}
	done := review()
	if done.Active != 0 || done.Deliveries != 1 {
		t.Fatal("completed delivery missing")
	}
	if replay, err := remove(done); err != nil || replay {
		t.Fatal("confirmation", replay, err)
	}
	if replay, err := remove(done); err != nil || !replay {
		t.Fatal("late replay", replay, err)
	}
	var count int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "NotificationDelivery" WHERE "channelId"='fixture'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("orphan delivery", count, err)
	}
	if err := e.Store.EndWebSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	if _, err := remove(done); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("revoked replay", err)
	}
}
