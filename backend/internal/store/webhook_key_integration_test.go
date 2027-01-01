//go:build integration

package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/secret"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestWebhookKeyWriter(t *testing.T) {
	e := storetest.New(t)
	ctx := t.Context()
	const session = "web_0123456789abcdef0123456789abcdef"
	const master = "synthetic-rotation-master"
	if err := e.Store.StartWebSession(ctx, session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	envelope, err := secret.NewWebhookEnvelope(master)
	if err != nil {
		t.Fatal(err)
	}
	e.Exec(`INSERT INTO "NotificationChannel" (id,type,name,config,"secretEnc","updatedAt") VALUES ('fixture','WEBHOOK','Fixture','{}',?,?)`, envelope, e.Now)
	review := func() domain.WebhookReview {
		t.Helper()
		view, _, err := e.Store.NotificationPreferences(ctx, session, "", nil, e.Now)
		if err != nil || len(view.Channels) != 1 {
			t.Fatal("review", err)
		}
		return domain.WebhookReview{ID: "fixture", Confirm: true, Revision: view.Channels[0].Revision}
	}
	body := review()
	call := func(key string) (string, bool, error) {
		return e.Store.WebhookKey(ctx, session, key, master, body, key != "", e.Now)
	}
	const key = "webhook-writer-fixture"
	checkConflict := func() {
		t.Helper()
		for _, k := range []string{"", key} {
			if value, replay, err := call(k); value != "" || replay || !errors.Is(err, store.ErrConflict) {
				t.Fatal("stale or concurrent access", replay, err)
			}
		}
	}
	e.Exec(`UPDATE "NotificationChannel" SET config='{"url":"https://changed.invalid"}'`)
	checkConflict()
	body = review()
	if !strings.HasPrefix(e.DatabaseURL(), "file:") {
		tx, err := e.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `UPDATE "NotificationChannel" SET name='Other'`); err != nil {
			t.Fatal(err)
		}
		checkConflict()
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
	}
	if value, replay, err := call(key); value != "" || replay || err != nil {
		t.Fatal("first rotation", replay, err)
	}
	if _, _, err := call(""); !errors.Is(err, store.ErrConflict) {
		t.Fatal("old review disclosed replacement", err)
	}
	if value, replay, err := call(key); value != "" || !replay || err != nil {
		t.Fatal("rotation retry", replay, err)
	}
}
