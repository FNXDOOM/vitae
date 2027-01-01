//go:build integration

package store_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestNotificationEventBounds(t *testing.T) {
	e := storetest.New(t)
	ctx := t.Context()
	const session = "web_0123456789abcdef0123456789abcdef"
	if err := e.Store.StartWebSession(ctx, session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.Exec(`INSERT INTO "NotificationChannel" (id,name,type,config,"updatedAt") VALUES ('fixture','Fixture','EMAIL','{}',?)`, e.Now)
	read := func() (domain.NotificationPreferences, error) {
		view, _, err := e.Store.NotificationPreferences(ctx, session, "", nil, e.Now)
		return view, err
	}
	for _, bad := range []string{`[]`, `{"draft.ready":null}`, `{"portal.updated":0}`, `{"agent.run.finished":"true"}`} {
		e.Exec(`UPDATE "NotificationChannel" SET events=?`, bad)
		if _, err := read(); !errors.Is(err, store.ErrConflict) {
			t.Fatal("accepted ambiguous event data", bad, err)
		}
	}
	padding := strings.Repeat("x", (64<<10)-len(`{"future":"","version.new":true}`))
	e.Exec(`UPDATE "NotificationChannel" SET events=?`, `{"future":"`+padding+`"}`)
	before, err := read()
	if err != nil {
		t.Fatal(err)
	}
	on := true
	edit := domain.NotificationEdit{ID: "fixture", Revision: before.Channels[0].Revision, Confirm: true, Action: "event", Event: "version.new", On: &on}
	_, _, err = e.Store.NotificationPreferences(ctx, session, "bounded-event-key", &edit, e.Now)
	sqlite := strings.HasPrefix(e.DatabaseURL(), "file:")
	if (sqlite && err != nil) || (!sqlite && !errors.Is(err, store.ErrConflict)) {
		t.Fatal("unexpected stored event limit", err)
	}
	after, err := read()
	if err != nil || after.Channels[0].Events["version.new"] != sqlite {
		t.Fatal("event preferences inaccessible or partial write", err)
	}
}

func TestNotificationDestinationRevision(t *testing.T) {
	e := storetest.New(t)
	ctx := t.Context()
	const session = "web_0123456789abcdef0123456789abcdef"
	if err := e.Store.StartWebSession(ctx, session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.Exec(`INSERT INTO "NotificationChannel" (id,name,type,config,"pausedAt","updatedAt") VALUES ('fixture','Fixture','WEBHOOK','{}',?,?)`, e.Now, e.Now)
	edit := domain.NotificationEdit{ID: "fixture", Action: "resume", Confirm: true}
	review := func() {
		t.Helper()
		view, _, err := e.Store.NotificationPreferences(ctx, session, "", nil, e.Now)
		if err != nil || len(view.Channels) != 1 || !view.Channels[0].Paused {
			t.Fatal("expected one paused channel", err)
		}
		edit.Revision = view.Channels[0].Revision
	}
	write := func() (bool, error) {
		_, replay, err := e.Store.NotificationPreferences(ctx, session, "resume-fixture-key", &edit, e.Now)
		return replay, err
	}
	for _, change := range []string{
		`UPDATE "NotificationChannel" SET config='{"url":"https://changed.invalid"}'`,
		`UPDATE "NotificationChannel" SET "secretEnc"='replacement'`,
		`UPDATE "NotificationChannel" SET "failuresInARow"=11`,
		`UPDATE "NotificationChannel" SET events='{"unknown":true}'`,
	} {
		review()
		e.Exec(change)
		if _, err := write(); !errors.Is(err, store.ErrConflict) {
			t.Fatal("stale channel accepted", err)
		}
	}
	review()
	if !strings.HasPrefix(e.DatabaseURL(), "file:") {
		tx, err := e.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `LOCK TABLE "NotificationChannel" IN ROW EXCLUSIVE MODE`); err != nil {
			t.Fatal(err)
		}
		if _, err := write(); !errors.Is(err, store.ErrConflict) {
			t.Fatal("overlapping channel writer", err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
	}
	if replay, err := write(); err != nil || replay {
		t.Fatal("rejected changes consumed a receipt", replay, err)
	}
	e.Exec(`UPDATE "NotificationChannel" SET "pausedAt"=?`, e.Now)
	if replay, err := write(); err != nil || !replay {
		t.Fatal("retry after a second pause", replay, err)
	}
	review()
	if err := e.Store.EndWebSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	if _, err := write(); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("revoked session", err)
	}
}
