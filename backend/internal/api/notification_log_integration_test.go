//go:build integration

package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func TestNotificationLog(t *testing.T) {
	const path = "/api/browser/v1/notification-log"
	e, first, second := browserSettingsFixture(t)

	foreignOrigin := maps.Clone(first)
	foreignOrigin["Origin"] = "https://other.example"
	for _, tc := range []struct {
		name    string
		headers map[string]string
	}{
		{name: "signed in", headers: first},
		{name: "anonymous", headers: nil},
		{name: "foreign origin", headers: foreignOrigin},
	} {
		if r := e.request(t, http.MethodGet, path, nil, tc.headers); r.Code != http.StatusNotFound {
			t.Fatalf("%s disabled GET: %d %s", tc.name, r.Code, r.Body)
		}
	}

	e.server.config.NotificationLog = true
	empty := e.request(t, http.MethodGet, path, nil, first)
	if empty.Code != http.StatusOK || strings.TrimSpace(empty.Body.String()) != `{"items":[]}` {
		t.Fatalf("empty notification log: %d %s", empty.Code, empty.Body)
	}

	db := e.database
	placeholder := db.JSONPlaceholder()
	base := db.Now.Add(-time.Hour)
	ts := func(value time.Time) string {
		return value.UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
	}
	type channelFixture struct {
		id, name, kind, config, secret string
	}
	channels := []channelFixture{
		{
			id: "notif-log-email", name: "Digest", kind: "EMAIL",
			config: `{"host":"smtp.private-channel-config-marker.invalid","port":2525,"user":"private-channel-config-marker","from":"from@example.invalid","to":"to@example.invalid"}`,
			secret: "private-channel-secret-marker-email",
		},
		{
			id: "notif-log-webhook", name: "Webhook", kind: "WEBHOOK",
			config: `{"url":"https://hooks.private-channel-config-marker.invalid/private-path-marker"}`,
			secret: "private-channel-secret-marker-webhook",
		},
		{
			id: "notif-log-ntfy", name: "Phone", kind: "NTFY",
			config: `{"server":"https://ntfy.private-channel-config-marker.invalid","topic":"private-channel-config-marker"}`,
			secret: "private-channel-secret-marker-ntfy",
		},
	}
	for i, c := range channels {
		db.Exec(`INSERT INTO "NotificationChannel" ("id","type","name","config","secretEnc","sort","createdAt","updatedAt")
			VALUES (?, ?, ?, `+placeholder+`, ?, ?, ?, ?)`,
			c.id, c.kind, c.name, c.config, c.secret, i, ts(base), ts(base))
	}
	db.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES (?,?,?)`,
		"unrelatedNotificationLogMarker", "private-setting-value-marker", base)

	eventLabels := map[string]string{
		"agent.run.finished": "Agent run finished",
		"portal.withdrawn":   "A portal you use was withdrawn",
		"portal.updated":     "An update for a portal you use",
		"draft.ready":        "A draft is ready",
		"documents.written":  "Documents written",
		"reply.arrived":      "A reply arrived",
		"interview.tomorrow": "An interview tomorrow",
		"followup.due":       "A follow-up is due",
		"version.new":        "A new Vitae version",
		"test":               "Send a test",
	}
	label := func(event string) string {
		if text, ok := eventLabels[event]; ok {
			return text
		}
		return "Unknown event"
	}
	eventKeys := []string{
		"agent.run.finished", "portal.withdrawn", "portal.updated", "draft.ready",
		"documents.written", "reply.arrived", "interview.tomorrow", "followup.due",
		"version.new", "test", "future.private-raw-event-marker",
	}
	statuses := []string{"PENDING", "SENDING", "SENT", "FAILED"}

	type deliveryFixture struct {
		id, channel, event, status string
		attempts                   int
		createdAt, updatedAt       time.Time
		sentAt                     *time.Time
	}
	var inserted []deliveryFixture
	const total = 55
	for i := range total {
		id := fmt.Sprintf("private-delivery-id-marker-%02d", i)
		channel := channels[i%len(channels)]
		event := eventKeys[i%len(eventKeys)]
		status := statuses[i%len(statuses)]
		attempts := i % 5
		createdAt := base.Add(time.Duration(i/2) * time.Second)
		updatedAt := createdAt.Add(2 * time.Minute)
		var sentAt *time.Time
		if status == "SENT" || i%7 == 0 {
			sent := createdAt.Add(time.Minute)
			sentAt = &sent
		}
		var sentValue any
		if sentAt != nil {
			sentValue = ts(*sentAt)
		}
		var errorValue any
		if status == "FAILED" {
			errorValue = fmt.Sprintf("private-delivery-error-marker-%02d", i)
		}
		message := fmt.Sprintf(`{"title":"Synthetic notice","text":"private-delivery-message-marker-%02d"}`, i)
		db.Exec(`INSERT INTO "NotificationDelivery" ("id","channelId","event","message","status","attempts","nextAt","error","sentAt","createdAt","updatedAt")
			VALUES (?, ?, ?, `+placeholder+`, ?, ?, ?, ?, ?, ?, ?)`,
			id, channel.id, event, message, status, attempts, ts(createdAt), errorValue, sentValue, ts(createdAt), ts(updatedAt))
		inserted = append(inserted, deliveryFixture{
			id: id, channel: channel.name, event: event, status: status, attempts: attempts,
			createdAt: createdAt, updatedAt: updatedAt, sentAt: sentAt,
		})
	}

	type itemView struct {
		At       string `json:"at"`
		Channel  string `json:"channel"`
		Event    string `json:"event"`
		Status   string `json:"status"`
		Attempts int    `json:"attempts"`
	}
	type logView struct {
		Items []itemView `json:"items"`
	}
	sorted := append([]deliveryFixture(nil), inserted...)
	sort.Slice(sorted, func(i, j int) bool {
		if !sorted[i].createdAt.Equal(sorted[j].createdAt) {
			return sorted[i].createdAt.After(sorted[j].createdAt)
		}
		return sorted[i].id > sorted[j].id
	})
	if len(sorted) > 50 {
		sorted = sorted[:50]
	}
	expected := make([]itemView, 0, len(sorted))
	for _, d := range sorted {
		at := d.updatedAt
		if d.sentAt != nil {
			at = *d.sentAt
		}
		expected = append(expected, itemView{
			At:       at.UTC().Format("2006-01-02T15:04:05.000Z"),
			Channel:  d.channel,
			Event:    label(d.event),
			Status:   d.status,
			Attempts: d.attempts,
		})
	}
	if len(expected) != 50 {
		t.Fatalf("expected 50 items, built %d", len(expected))
	}
	if expected[0].Channel != "Digest" || expected[0].Event != "Unknown event" || expected[0].Status != "SENT" || expected[0].Attempts != 4 ||
		expected[0].At != base.Add(87*time.Second).UTC().Format("2006-01-02T15:04:05.000Z") {
		t.Fatalf("unexpected newest item: %+v", expected[0])
	}
	if expected[1].Channel != "Phone" || expected[2].Channel != "Webhook" {
		t.Fatalf("createdAt ties not ordered by id descending: %+v %+v", expected[1], expected[2])
	}
	if expected[49].Channel != "Phone" || expected[49].Event != "A reply arrived" || expected[49].Status != "SENDING" ||
		expected[49].At != base.Add(122*time.Second).UTC().Format("2006-01-02T15:04:05.000Z") {
		t.Fatalf("unexpected oldest included item: %+v", expected[49])
	}

	privacyMarkers := []string{
		"private-delivery-id-marker",
		"private-delivery-message-marker",
		"private-delivery-error-marker",
		"private-channel-config-marker",
		"private-channel-secret-marker",
		"private-path-marker",
		"private-setting-value-marker",
		"future.private-raw-event-marker",
	}
	read := func(headers map[string]string) *logView {
		t.Helper()
		r := e.request(t, http.MethodGet, path, nil, headers)
		if r.Code != http.StatusOK {
			t.Fatalf("GET notification log: %d %s", r.Code, r.Body)
		}
		body := r.Body.String()
		for _, marker := range privacyMarkers {
			if strings.Contains(body, marker) {
				t.Fatalf("GET notification log exposed %q", marker)
			}
		}
		var top map[string]json.RawMessage
		if err := json.Unmarshal(r.Body.Bytes(), &top); err != nil {
			t.Fatalf("decode notification log: %v; body %s", err, r.Body)
		}
		if len(top) != 1 || top["items"] == nil {
			t.Fatalf("unexpected notification log fields: %s", r.Body)
		}
		var rawItems []map[string]json.RawMessage
		if err := json.Unmarshal(top["items"], &rawItems); err != nil {
			t.Fatalf("decode notification log items: %v; body %s", err, r.Body)
		}
		allowed := map[string]bool{"at": true, "channel": true, "event": true, "status": true, "attempts": true}
		for _, item := range rawItems {
			if len(item) != len(allowed) {
				t.Fatalf("unexpected notification log item fields: %v", item)
			}
			for field := range item {
				if !allowed[field] {
					t.Fatalf("unexpected notification log item field %q", field)
				}
			}
		}
		if !strings.Contains(body, `"Send a test"`) || !strings.Contains(body, `"Unknown event"`) {
			t.Fatalf("missing synthetic event labels: %s", r.Body)
		}
		view := decodeBody[logView](t, r)
		if !reflect.DeepEqual(view.Items, expected) {
			t.Fatalf("notification log = %+v, want %+v", view.Items, expected)
		}
		return &view
	}

	initial := read(first)
	if other := read(second); !reflect.DeepEqual(other, initial) {
		t.Fatal("another browser read a different notification log")
	}
	if r := e.request(t, http.MethodGet, path+"?limit=1", nil, first); r.Code != http.StatusBadRequest {
		t.Fatalf("query accepted: %d %s", r.Code, r.Body)
	}

	device := bearer(e.issueToken(t, false))
	withoutScope := maps.Clone(first)
	delete(withoutScope, webScopeHeader)
	wrongScope := maps.Clone(first)
	wrongScope[webScopeHeader] = second[webScopeHeader]
	for _, tc := range []struct {
		name    string
		headers map[string]string
		status  int
	}{
		{name: "device bearer", headers: device, status: http.StatusForbidden},
		{name: "device bearer with browser scope", headers: map[string]string{"Authorization": device["Authorization"], "Origin": localOrigin, webScopeHeader: first[webScopeHeader]}, status: http.StatusForbidden},
		{name: "missing browser scope", headers: withoutScope, status: http.StatusForbidden},
		{name: "foreign origin", headers: foreignOrigin, status: http.StatusForbidden},
		{name: "missing cookie", headers: map[string]string{"Origin": localOrigin, webScopeHeader: first[webScopeHeader]}, status: http.StatusUnauthorized},
		{name: "another browser's scope", headers: wrongScope, status: http.StatusUnauthorized},
	} {
		if r := e.request(t, http.MethodGet, path, nil, tc.headers); r.Code != tc.status {
			t.Fatalf("%s GET: %d %s; want %d", tc.name, r.Code, r.Body, tc.status)
		}
	}

	newestID := "private-delivery-id-marker-54"
	expectConflict := func(name string) {
		t.Helper()
		r := e.request(t, http.MethodGet, path, nil, first)
		if r.Code != http.StatusConflict {
			t.Fatalf("%s: %d %s; want 409", name, r.Code, r.Body)
		}
	}
	db.Exec(`UPDATE "NotificationDelivery" SET "attempts"=-1 WHERE id=?`, newestID)
	expectConflict("negative attempts")
	db.Exec(`UPDATE "NotificationDelivery" SET "attempts"=4 WHERE id=?`, newestID)

	db.Exec(`UPDATE "NotificationChannel" SET name=? WHERE id=?`, strings.Repeat("x", 61), "notif-log-email")
	expectConflict("overlong channel name")
	db.Exec(`UPDATE "NotificationChannel" SET name=? WHERE id=?`, "   ", "notif-log-email")
	expectConflict("blank channel name")
	db.Exec(`UPDATE "NotificationChannel" SET name=? WHERE id=?`, "Digest", "notif-log-email")

	if strings.HasPrefix(db.DatabaseURL(), "file:") {
		db.Exec(`UPDATE "NotificationDelivery" SET status='BOGUS' WHERE id=?`, newestID)
		expectConflict("invalid status")
		db.Exec(`UPDATE "NotificationDelivery" SET status='SENT' WHERE id=?`, newestID)

		db.Exec(`UPDATE "NotificationDelivery" SET "updatedAt"='not-a-timestamp' WHERE id=?`, newestID)
		expectConflict("invalid timestamp")
		db.Exec(`UPDATE "NotificationDelivery" SET "updatedAt"=? WHERE id=?`, ts(base.Add(27*time.Second+2*time.Minute)), newestID)
	}

	if final := read(first); !reflect.DeepEqual(final, initial) {
		t.Fatal("invalid stored data changed the notification log")
	}

	if err := db.Store.EndWebSession(t.Context(), second[webScopeHeader]); err != nil {
		t.Fatal(err)
	}
	if r := e.request(t, http.MethodGet, path, nil, second); r.Code != http.StatusUnauthorized {
		t.Fatalf("revoked browser GET: %d %s", r.Code, r.Body)
	}
}
