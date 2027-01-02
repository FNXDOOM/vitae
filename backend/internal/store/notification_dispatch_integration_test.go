//go:build integration

package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/notification"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestNotificationHistoryRetention(t *testing.T) {
	e := storetest.New(t)
	e.Exec(`INSERT INTO "NotificationChannel"(id,name,type,config,"updatedAt") VALUES ('history','History','NTFY','{}',?)`, e.Now.Format(time.RFC3339))
	for i := range 305 {
		status, reason := "SENT", ""
		switch i {
		case 0:
			status = "PENDING"
		case 1:
			status = "SENDING"
		case 2:
			status, reason = "FAILED", "Delivery outcome unknown. Check the receiver before sending again."
		case 3:
			status, reason = "FAILED", "Rejected"
		}
		e.Exec(`INSERT INTO "NotificationDelivery"(id,"channelId",event,message,status,error,"createdAt","updatedAt") VALUES (?,'history','test','{}',?,?,?,?)`, fmt.Sprintf("row%03d", i), status, reason, e.Now.Add(time.Duration(i)*time.Second).Format(time.RFC3339), e.Now.Format(time.RFC3339))
	}
	// SQLite may mix offsets. PostgreSQL's timestamp without time zone
	// stores UTC wall time, so keep the original UTC fixture there.
	if strings.HasPrefix(e.DatabaseURL(), "file:") {
		e.Exec(`UPDATE "NotificationDelivery" SET "createdAt"=? WHERE id='row304'`, e.Now.Add(304*time.Second).In(time.FixedZone("west", -7*3600)).Format(time.RFC3339))
	}
	const session = "web_0123456789abcdef0123456789abcdef"
	if err := e.Store.StartWebSession(t.Context(), session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.Exec(`UPDATE "NotificationDelivery" SET attempts=4 WHERE id='row304'`)
	log, err := e.Store.NotificationLog(t.Context(), session, e.Now)
	if err != nil || len(log.Items) != 50 || log.Items[0].Attempts != 4 {
		t.Fatal("latest delivery misplaced", err)
	}
	for _, want := range []int64{100, 2, 0} {
		count, err := e.Store.SweepNotificationHistory(t.Context(), e.Now)
		if err != nil || count.Deliveries != want {
			t.Fatal(count, err)
		}
	}
	var n int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "NotificationDelivery" WHERE id<='row002' OR id>='row105'`).Scan(&n); err != nil || n != 203 {
		t.Fatal(n, err)
	}
}

func TestNotificationDispatchIsolation(t *testing.T) {
	e := storetest.New(t)
	ctx := t.Context()
	const session = "web_0123456789abcdef0123456789abcdef"
	if err := e.Store.StartWebSession(ctx, session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	const payload = `{"event":"documents.written","title":"Your resume is ready","text":"For Engineer. Nothing is sent until you say so.","link":null,"at":"2026-01-01T00:00:00.000Z","data":{"applicationId":"fixture","title":"Engineer","company":"","resume":true,"letter":false}}`
	for _, id := range []string{"blocked", "enabled", "disabled"} {
		events := "{}"
		if id == "disabled" {
			events = `{"documents.written":false}`
		}
		e.Exec(`INSERT INTO "NotificationChannel"(id,name,type,config,events,"updatedAt") VALUES (?,?,'NTFY',?,?,?)`, id, id, `{"server":"https://`+id+`.invalid","topic":"alerts"}`, events, e.Now.Format(time.RFC3339))
	}
	insert := func(id, channel, event, body string) {
		e.Exec(`INSERT INTO "NotificationDelivery"(id,"channelId",event,message,"nextAt","updatedAt") VALUES (?,?,?,?,?,?)`, id, channel, event, body, e.Now.Format(time.RFC3339), e.Now.Format(time.RFC3339))
	}
	insert("a", "blocked", "documents.written", payload)
	insert("b", "disabled", "documents.written", payload)
	insert("c", "enabled", "future.event", `{}`)
	insert("d", "enabled", "documents.written", `{"private":"not for dispatch"}`)
	e.Exec(`UPDATE "NotificationChannel" SET "onlyNew"=true WHERE id='enabled'`)
	insert("d2", "enabled", "agent.run.finished", `{"event":"agent.run.finished","title":"Agent run finished","text":"No news.","link":null,"at":"2026-01-01T00:00:00.000Z","data":{"newCount":0,"searches":[],"failed":[],"postings":[],"path":"/positions"}}`)
	insert("e", "enabled", "documents.written", payload)
	allow := map[string]bool{"NTFY=https://enabled.invalid": true, "NTFY=https://disabled.invalid": true}
	calls := 0
	send := func(_ context.Context, target notification.Target, m notification.Message) string {
		calls++
		if target.URL != "https://enabled.invalid" || m.Event != "documents.written" {
			t.Fatal("invalid dispatch")
		}
		var review domain.ChannelSummary
		view, _, err := e.Store.NotificationChannels(ctx, session, "", "fixture", nil, e.Now)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range view.Channels {
			if c.ID == "enabled" {
				review = c
			}
		}
		if _, _, err := e.Store.NotificationTest(ctx, session, "overlapping-test-key", "fixture", domain.WebhookReview{ID: "enabled", Revision: review.Revision, Confirm: true}, allow, func(context.Context, notification.Target, notification.Message) string {
			t.Fatal("overlapping test")
			return ""
		}, e.Now); !errors.Is(err, store.ErrConflict) {
			t.Fatal("missing dispatch guard", err)
		}
		e.Exec(`UPDATE "GoWorkerLease" SET owner='other',expires=0 WHERE queue='notification'`)
		return "SENT"
	}
	dispatch := func(worker context.Context) (bool, error) {
		return e.Store.DeliverNotification(worker, "fixture", allow, send, e.Now)
	}
	if _, err := dispatch(ctx); !errors.Is(err, store.ErrValidation) {
		t.Fatal("unleased dispatch", err)
	}
	worker, release, err := e.Store.AcquireWorkerLease(ctx, "notification")
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	for range 3 {
		if handled, err := dispatch(worker); err != nil || !handled || calls != 0 {
			t.Fatal("invalid row disposition", handled, err, calls)
		}
	}
	if _, err := dispatch(worker); !errors.Is(err, store.ErrConflict) || calls != 1 {
		t.Fatal("lost ownership at completion", err, calls)
	}
	next, stop, err := e.Store.AcquireWorkerLease(ctx, "notification")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if handled, err := dispatch(next); err != nil || handled || calls != 1 {
		t.Fatal("takeover repeated dispatch", handled, err, calls)
	}
	log, err := e.Store.NotificationLog(ctx, session, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, item := range log.Items {
		counts[item.Status]++
	}
	if counts["UNKNOWN"] != 1 || counts["FAILED"] != 3 || counts["PENDING"] != 2 {
		t.Fatal("incorrect outcomes", counts)
	}
}
