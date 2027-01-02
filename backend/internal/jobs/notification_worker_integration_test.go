//go:build integration

package jobs_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/notification"
	"github.com/FNXDOOM/vitae/backend/internal/secret"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestAutomaticNotificationWorker(t *testing.T) {
	e := storetest.New(t)
	const master = "notification-worker-fixture"
	var hits atomic.Int32
	receiver := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		var body struct {
			Event string
			Data  struct {
				ApplicationID string
				Resume        bool
			}
		}
		if r.Method != "POST" || r.URL.Path != "/events" || r.Header.Get("X-Dossier-Event") != "documents.written" || r.Header.Get("X-Dossier-Signature") == "" || json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body) != nil || body.Event != "documents.written" || body.Data.ApplicationID != "fixture" || !body.Data.Resume {
			t.Error("unexpected automatic webhook")
		}
		w.WriteHeader(204)
	}))
	defer receiver.Close()
	roots := x509.NewCertPool()
	roots.AddCert(receiver.Certificate())
	sender := notification.Sender{TLSConfig: &tls.Config{RootCAs: roots}}
	key, err := secret.NewWebhookEnvelope(master)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	e.Exec(`INSERT INTO "NotificationChannel"(id,name,type,config,"secretEnc","updatedAt") VALUES ('hook','Fixture','WEBHOOK',?,?,?)`, `{"url":"`+receiver.URL+`/events"}`, key, now)
	e.Exec(`INSERT INTO "NotificationDelivery"(id,"channelId",event,message,"nextAt","updatedAt") VALUES ('queued','hook','documents.written',?,?,?)`,
		`{"event":"documents.written","title":"Your resume is ready","text":"For Engineer. Nothing is sent until you say so.","link":null,"at":"2026-01-01T00:00:00.000Z","data":{"applicationId":"fixture","title":"Engineer","company":"","resume":true,"letter":false}}`, now, now)
	delivered := make(chan struct{}, 1)
	send := func(ctx context.Context, target notification.Target, message notification.Message) string {
		result := sender.Send(ctx, target, message)
		select {
		case delivered <- struct{}{}:
		default:
		}
		return result
	}
	ready := make(chan struct{})
	start := func() (func(context.Context) error, error) {
		return jobs.StartNotificationDelivery(t.Context(), e.Store, master, map[string]bool{"WEBHOOK=" + receiver.URL: true}, send, slog.New(slog.NewTextHandler(io.Discard, nil)), ready)
	}
	stop, err := start()
	if err != nil {
		t.Fatal(err)
	}
	defer stop(t.Context())
	if other, err := start(); err == nil {
		other(t.Context())
		t.Fatal("second owner accepted")
	}
	if err := stop(t.Context()); err != nil || hits.Load() != 0 {
		t.Fatal("startup dispatched before ready", err)
	}
	stop, err = start()
	if err != nil {
		t.Fatal(err)
	}
	defer stop(t.Context())
	close(ready)
	select {
	case <-delivered:
	case <-time.After(10 * time.Second):
		t.Fatal("no dispatch")
	}
	shutdown, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := stop(shutdown); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "NotificationDelivery" WHERE id='queued' AND status='SENT' AND attempts=1 AND "sentAt" IS NOT NULL`).Scan(&count); err != nil || count != 1 || hits.Load() != 1 {
		t.Fatal("dispatch not recorded once", hits.Load(), count, err)
	}
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "GoWorkerLease" WHERE queue='notification'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("lease not released", err)
	}
}
