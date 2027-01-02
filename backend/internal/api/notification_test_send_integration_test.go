//go:build integration

package api

import (
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/notification"
	"github.com/FNXDOOM/vitae/backend/internal/secret"
)

func TestNotificationTestSend(t *testing.T) {
	e, first, second := browserSettingsFixture(t)
	const path = "/api/browser/v1/notification-test"
	const channels = "/api/browser/v1/notification-channels"
	const key = "sample-delivery-confirmation"
	db := e.database
	cfg := &e.server.config
	cfg.NotificationChannels = true
	if r := e.request(t, "POST", path, nil, nil); r.Code != 404 {
		t.Fatal("disabled", r.Code)
	}
	cfg.NotificationTests = true
	cfg.NotificationTargets = map[string]bool{"NTFY=https://fixture.invalid": true}
	if !e.server.capabilities(domain.Identity{Web: true})["settings.notificationTests"] || e.server.capabilities(domain.Identity{})["settings.notificationTests"] {
		t.Fatal("capability")
	}
	value, err := secret.EncryptNotification("synthetic-token", testSecret)
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`INSERT INTO "NotificationChannel"(id,name,type,config,"secretEnc","pausedAt","failuresInARow","updatedAt") VALUES ('test-id','Fixture','NTFY','{"server":"https://fixture.invalid","topic":"synthetic-topic"}',?,?,10,?)`, value, db.Now, db.Now)
	review := func() domain.WebhookReview {
		t.Helper()
		r := e.request(t, "GET", channels, nil, first)
		if r.Code != 200 {
			t.Fatal("list", r.Code)
		}
		c := decodeBody[domain.ChannelList](t, r).Channels[0]
		return domain.WebhookReview{ID: c.ID, Revision: c.Revision, Confirm: true}
	}
	post := func(headers map[string]string, k string, body any, code int, status string, replay bool) {
		t.Helper()
		h := maps.Clone(headers)
		if k != "" {
			h["Idempotency-Key"] = k
		}
		r := e.request(t, "POST", path, body, h)
		if r.Code != code || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("got %d expected %d, replay %t", r.Code, code, replay)
		}
		if code == 200 && strings.TrimSpace(r.Body.String()) != `{"status":"`+status+`"}` {
			t.Fatal("unexpected response")
		}
		if strings.Contains(r.Body.String(), "synthetic-") || strings.Contains(r.Body.String(), "fixture.invalid") {
			t.Fatal("private data returned")
		}
	}
	body := review()
	calls := 0
	outcome := "SENT"
	e.server.sendNotification = func(ctx context.Context, target notification.Target, msg notification.Message) string {
		calls++
		if target.Secret != "synthetic-token" || target.Topic != "synthetic-topic" || target.Kind != "NTFY" || msg.Event != "test" || !reflect.DeepEqual(msg.Data, map[string]bool{"test": true}) || msg.Link != nil || !strings.Contains(msg.Text, "Fixture") {
			t.Fatal("unexpected dispatch")
		}
		if calls == 1 {
			post(first, key, body, 200, "UNKNOWN", true)
			post(first, key+"-overlap", body, 409, "", false)
			h := maps.Clone(first)
			h["Idempotency-Key"] = "delete-during-test"
			r := e.request(t, "POST", channels, map[string]any{"id": body.ID, "revision": body.Revision, "confirm": true, "action": "delete"}, h)
			if r.Code != 409 {
				t.Fatal("deleted during dispatch", r.Code)
			}
		}
		return outcome
	}
	foreign := maps.Clone(first)
	foreign["Origin"] = "https://other.invalid"
	post(foreign, key, body, 403, "", false)
	post(bearer(e.issueToken(t, false)), key, body, 403, "", false)
	post(first, "", body, 400, "", false)
	bad := body
	bad.Confirm = false
	post(first, key, bad, 400, "", false)
	post(first, key, map[string]any{"id": body.ID, "revision": body.Revision, "confirm": true, "url": "https://other.invalid"}, 400, "", false)
	cfg.NotificationTargets = map[string]bool{"WEBHOOK=https://fixture.invalid": true}
	post(first, key, body, 409, "", false)
	cfg.NotificationTargets = map[string]bool{"NTFY=https://fixture.invalid": true}
	db.Exec(`UPDATE "NotificationChannel" SET "secretEnc"='bad'`)
	post(first, key, review(), 409, "", false)
	db.Exec(`UPDATE "NotificationChannel" SET "secretEnc"=?`, value)
	if calls != 0 {
		t.Fatal("unapproved send")
	}
	post(first, key, body, 200, "SENT", false)
	post(first, key, body, 200, "SENT", true)
	post(second, key, body, 409, "", false)
	post(first, key, review(), 409, "", false)
	outcome = "FAILED"
	post(first, key+"-fail", review(), 200, "FAILED", false)
	outcome = "UNKNOWN"
	next := review()
	post(first, key+"-unknown", next, 200, "UNKNOWN", false)
	post(first, key+"-unknown", next, 200, "UNKNOWN", true)
	var total, accepted, rejected int
	var saved string
	var payload map[string]json.RawMessage
	if err := db.DB.QueryRow(`SELECT message FROM "NotificationDelivery" WHERE status='SENT' AND "channelId"='test-id'`).Scan(&saved); err != nil || json.Unmarshal([]byte(saved), &payload) != nil || len(payload) != 6 || string(payload["event"]) != `"test"` || string(payload["link"]) != "null" || strings.Contains(saved, "synthetic-") || strings.Contains(saved, "fixture.invalid") {
		t.Fatal("unexpected saved notification message", err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*), SUM(CASE WHEN status='SENT' THEN 1 ELSE 0 END),SUM(CASE WHEN status='FAILED' THEN 1 ELSE 0 END) FROM "NotificationDelivery" WHERE "channelId"='test-id'`).Scan(&total, &accepted, &rejected); err != nil || total != 2 || accepted != 1 || rejected != 1 {
		t.Fatal("test log", err, total, accepted, rejected)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "NotificationChannel" WHERE "pausedAt" IS NOT NULL AND "failuresInARow"=10`).Scan(&total); err != nil || total != 1 {
		t.Fatal("pause changed", err)
	}
	if err := db.Store.EndWebSession(t.Context(), first[webScopeHeader]); err != nil {
		t.Fatal(err)
	}
	post(first, key, body, 401, "", false)
	if calls != 3 {
		t.Fatal("dispatch count", calls)
	}
}
