//go:build integration

package api

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestNotificationPreferences(t *testing.T) {
	e, first, second := browserSettingsFixture(t)
	const path = "/api/browser/v1/notification-preferences"
	web := domain.Identity{Web: true}
	if e.server.capabilities(web)["settings.notifications"] {
		t.Fatal("disabled notification preferences advertised")
	}

	for _, tc := range []struct {
		name    string
		headers map[string]string
	}{
		{name: "signed in", headers: first},
		{name: "anonymous", headers: nil},
	} {
		if r := e.request(t, http.MethodGet, path, nil, tc.headers); r.Code != http.StatusNotFound {
			t.Fatalf("%s disabled GET: %d %s", tc.name, r.Code, r.Body)
		}
		if r := e.request(t, http.MethodPost, path, map[string]any{}, tc.headers); r.Code != http.StatusNotFound {
			t.Fatalf("%s disabled POST: %d %s", tc.name, r.Code, r.Body)
		}
	}

	e.server.config.NotificationPreferences = true
	if !e.server.capabilities(web)["settings.notifications"] || e.server.capabilities(domain.Identity{})["settings.notifications"] {
		t.Fatal("unexpected notification preferences capability")
	}

	db := e.database
	stamp := db.Now.Add(-time.Hour)
	ts := func(value time.Time) string {
		return value.UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
	}
	created := ts(stamp)
	pausedAt := ts(stamp.Add(-15 * time.Minute))
	placeholder := db.JSONPlaceholder()

	unrelated := map[string]string{
		"provider":         "LOCAL",
		"baseUrl":          "http://127.0.0.1:11434",
		"model":            "fixture-notifications-model",
		"apiKeyEnc":        "keep-encrypted-notifications-credential",
		"unrelatedSetting": "keep-notifications-me",
	}
	for key, value := range unrelated {
		db.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES (?,?,?)`, key, value, stamp)
	}

	const (
		defaultConfig  = `{"host":"smtp.synthetic-notifications-marker.invalid","port":2525,"user":"user-synthetic-notifications-marker","from":"from-synthetic-notifications-marker@example.invalid","to":"to-synthetic-notifications-marker@example.invalid"}`
		defaultSecret  = "synthetic-notifications-email-secret-marker"
		webhookConfig  = `{"url":"https://hooks.synthetic-notifications-marker.invalid/endpoint-secret-marker"}`
		webhookSecret  = "synthetic-notifications-webhook-secret-marker"
		ntfyConfig     = `{"server":"https://ntfy.synthetic-notifications-marker.invalid","topic":"topic-synthetic-notifications-marker"}`
		ntfySecret     = "synthetic-notifications-ntfy-secret-marker"
		webhookEvents  = `{"portal.withdrawn":false,"future.event":true,"future.off":false}`
		pausedEvents   = `{"reply.arrived":true}`
		deliveryText   = `{"title":"Synthetic notice","text":"Keep delivery unchanged","path":null}`
		failureMessage = "synthetic notification delivery failure"
	)
	leaks := []string{
		failureMessage, "Keep delivery unchanged", "future.event",
		"synthetic-notifications-",
		unrelated["baseUrl"],
		unrelated["model"],
		unrelated["apiKeyEnc"],
		unrelated["unrelatedSetting"],
	}

	db.Exec(`INSERT INTO "NotificationChannel" ("id","type","name","config","secretEnc","sort","createdAt","updatedAt")
		VALUES (?, 'EMAIL', ?, `+placeholder+`, ?, ?, ?, ?)`,
		"notif-default", "Digest", defaultConfig, defaultSecret, 0, created, created)
	db.Exec(`INSERT INTO "NotificationChannel" ("id","type","name","config","secretEnc","events","onlyNew","failuresInARow","pausedAt","sort","createdAt","updatedAt")
		VALUES (?, 'WEBHOOK', ?, `+placeholder+`, ?, `+placeholder+`, ?, ?, NULL, ?, ?, ?)`,
		"notif-webhook", "Webhook", webhookConfig, webhookSecret, webhookEvents, false, 0, 1, created, created)
	db.Exec(`INSERT INTO "NotificationChannel" ("id","type","name","config","secretEnc","events","onlyNew","failuresInARow","pausedAt","sort","createdAt","updatedAt")
		VALUES (?, 'NTFY', ?, `+placeholder+`, ?, `+placeholder+`, ?, ?, ?, ?, ?, ?)`,
		"notif-paused", "Phone", ntfyConfig, ntfySecret, pausedEvents, false, 10, pausedAt, 2, created, created)
	db.Exec(`INSERT INTO "NotificationDelivery" ("id","channelId","event","message","status","attempts","nextAt","error","sentAt","createdAt","updatedAt")
		VALUES (?, ?, ?, `+placeholder+`, 'SENT', 1, ?, NULL, ?, ?, ?)`,
		"notif-delivery-1", "notif-webhook", "agent.run.finished", deliveryText, created, created, created, created)
	db.Exec(`INSERT INTO "NotificationDelivery" ("id","channelId","event","message","status","attempts","nextAt","error","sentAt","createdAt","updatedAt")
		VALUES (?, ?, ?, `+placeholder+`, 'FAILED', 4, ?, ?, NULL, ?, ?)`,
		"notif-delivery-2", "notif-paused", "version.new", deliveryText, created, failureMessage, created, created)

	db.Exec(`INSERT INTO "NotificationDelivery" ("id","channelId","event","message","status","nextAt","createdAt","updatedAt")
		VALUES ('notif-pending','notif-paused','reply.arrived',`+placeholder+`,'PENDING',?,?,?)`,
		deliveryText, created, created, created)

	snapshot := func(query string, args ...any) [][]string {
		t.Helper()
		rows, err := db.DB.Query(testSQLParam(query), args...)
		if err != nil {
			t.Fatalf("snapshot query: %v", err)
		}
		defer rows.Close()
		columns, err := rows.Columns()
		if err != nil {
			t.Fatal(err)
		}
		var out [][]string
		for rows.Next() {
			values := make([]any, len(columns))
			targets := make([]any, len(columns))
			for i := range values {
				targets[i] = &values[i]
			}
			if err := rows.Scan(targets...); err != nil {
				t.Fatal(err)
			}
			row := make([]string, len(columns))
			for i, value := range values {
				switch v := value.(type) {
				case nil:
					row[i] = "<nil>"
				case []byte:
					row[i] = string(v)
				case time.Time:
					row[i] = v.UTC().Format(time.RFC3339Nano)
				default:
					row[i] = fmt.Sprint(v)
				}
			}
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	const channelRowQuery = `SELECT "id","type","name",events,"onlyNew","failuresInARow","pausedAt","updatedAt",config,"secretEnc" FROM "NotificationChannel"`
	channelRow := func(id string) []string {
		t.Helper()
		rows := snapshot(channelRowQuery+` WHERE "id"=?`, id)
		if len(rows) != 1 {
			t.Fatalf("channel %s rows = %d", id, len(rows))
		}
		return rows[0]
	}
	storedEvents := func(id string) map[string]any {
		t.Helper()
		var raw string
		if err := db.DB.QueryRow(testSQLParam(`SELECT events FROM "NotificationChannel" WHERE id=?`), id).Scan(&raw); err != nil {
			t.Fatalf("read channel %s events: %v", id, err)
		}
		var events map[string]any
		if err := json.Unmarshal([]byte(raw), &events); err != nil {
			t.Fatalf("channel %s events = %q: %v", id, raw, err)
		}
		return events
	}

	settingsBefore := snapshot(`SELECT "key",value,"updatedAt" FROM "Setting" ORDER BY "key"`)
	staticBefore := snapshot(`SELECT "id","type","name",config,"secretEnc" FROM "NotificationChannel" ORDER BY "id"`)
	deliveriesBefore := snapshot(`SELECT "id","channelId",event,message,status,attempts,"nextAt",error,"sentAt","createdAt","updatedAt" FROM "NotificationDelivery" ORDER BY "id"`)
	channelsBefore := snapshot(channelRowQuery + ` ORDER BY "id"`)
	defaultBefore := channelRow("notif-default")
	pausedBefore := channelRow("notif-paused")
	checkPreserved := func() {
		t.Helper()
		if got := snapshot(`SELECT "key",value,"updatedAt" FROM "Setting" ORDER BY "key"`); !reflect.DeepEqual(got, settingsBefore) {
			t.Fatal("unrelated settings changed")
		}
		if got := snapshot(`SELECT "id","type","name",config,"secretEnc" FROM "NotificationChannel" ORDER BY "id"`); !reflect.DeepEqual(got, staticBefore) {
			t.Fatal("channel config or secret changed")
		}
		if got := snapshot(`SELECT "id","channelId",event,message,status,attempts,"nextAt",error,"sentAt","createdAt","updatedAt" FROM "NotificationDelivery" ORDER BY "id"`); !reflect.DeepEqual(got, deliveriesBefore) {
			t.Fatal("notification deliveries changed")
		}
	}

	type eventView struct {
		Key   string `json:"key"`
		Label string `json:"label"`
		Hint  string `json:"hint"`
	}
	type channelView struct {
		ID       string          `json:"id"`
		Name     string          `json:"name"`
		Type     string          `json:"type"`
		Revision string          `json:"revision"`
		Paused   bool            `json:"paused"`
		Failures int             `json:"failures"`
		OnlyNew  bool            `json:"onlyNew"`
		Events   map[string]bool `json:"events"`
	}
	type preferencesView struct {
		Channels []channelView `json:"channels"`
		Events   []eventView   `json:"events"`
	}
	catalog := []eventView{
		{Key: "agent.run.finished", Label: "Agent run finished", Hint: "After each scheduled run: what's new for each search, and the portals that failed."},
		{Key: "portal.withdrawn", Label: "A portal you use was withdrawn", Hint: "The catalog took it back. It's paused until you look at it."},
		{Key: "portal.updated", Label: "An update for a portal you use", Hint: "The catalog has a newer version of it."},
		{Key: "draft.ready", Label: "A draft is ready", Hint: "When the job agent prepares a draft on its own. Prepare draft never sends it."},
		{Key: "documents.written", Label: "Documents written", Hint: "When New application has written the resume and cover letter you asked for. You can leave the page while it writes."},
		{Key: "reply.arrived", Label: "A reply arrived", Hint: "When the Gmail check finds a reply: who, about which application, never what it says."},
		{Key: "interview.tomorrow", Label: "An interview tomorrow", Hint: "At 18:00 the evening before, in your time zone."},
		{Key: "followup.due", Label: "A follow-up is due", Hint: "Applications with no news for a while, as the dashboard counts them."},
		{Key: "version.new", Label: "A new Vitae version", Hint: "Once per version, while Check for updates daily is on."},
	}
	defaults := map[string]bool{
		"agent.run.finished": true,
		"portal.withdrawn":   true,
		"portal.updated":     false,
		"draft.ready":        false,
		"documents.written":  true,
		"reply.arrived":      false,
		"interview.tomorrow": false,
		"followup.due":       false,
		"version.new":        false,
	}
	expected := func(changes map[string]bool) map[string]bool {
		out := maps.Clone(defaults)
		for key, on := range changes {
			out[key] = on
		}
		return out
	}
	read := func(headers map[string]string) preferencesView {
		t.Helper()
		r := e.request(t, http.MethodGet, path, nil, headers)
		if r.Code != http.StatusOK {
			t.Fatalf("GET notification preferences: %d %s", r.Code, r.Body)
		}
		body := r.Body.String()
		for _, hidden := range leaks {
			if strings.Contains(body, hidden) {
				t.Fatalf("GET notification preferences exposed %q", hidden)
			}
		}
		var shape struct {
			Channels []map[string]json.RawMessage `json:"channels"`
			Events   []map[string]json.RawMessage `json:"events"`
		}
		if err := json.Unmarshal(r.Body.Bytes(), &shape); err != nil {
			t.Fatalf("decode notification preferences shape: %v; body %s", err, r.Body)
		}
		channelFields := map[string]bool{"id": true, "name": true, "type": true, "revision": true, "paused": true, "failures": true, "onlyNew": true, "events": true}
		eventFields := map[string]bool{"key": true, "label": true, "hint": true}
		for _, channel := range shape.Channels {
			if len(channel) != len(channelFields) {
				t.Fatalf("unexpected channel fields: %v", channel)
			}
			for field := range channel {
				if !channelFields[field] {
					t.Fatalf("unexpected channel field %q", field)
				}
			}
		}
		for _, event := range shape.Events {
			if len(event) != len(eventFields) {
				t.Fatalf("unexpected event fields: %v", event)
			}
			for field := range event {
				if !eventFields[field] {
					t.Fatalf("unexpected event field %q", field)
				}
			}
		}
		v := decodeBody[preferencesView](t, r)
		if !reflect.DeepEqual(v.Events, catalog) {
			t.Fatalf("notification events = %+v, want %+v", v.Events, catalog)
		}
		if len(v.Channels) != 3 {
			t.Fatalf("notification channels = %d, want 3: %s", len(v.Channels), r.Body)
		}
		seen := map[string]bool{}
		for _, channel := range v.Channels {
			if seen[channel.ID] {
				t.Fatalf("duplicate channel %q", channel.ID)
			}
			seen[channel.ID] = true
			if len(channel.Revision) != 64 || strings.ToLower(channel.Revision) != channel.Revision {
				t.Fatalf("%s revision = %q, want 64 lowercase hex characters", channel.ID, channel.Revision)
			}
			if _, err := hex.DecodeString(channel.Revision); err != nil {
				t.Fatalf("%s revision = %q: %v", channel.ID, channel.Revision, err)
			}
			if channel.Events == nil {
				t.Fatalf("%s has null events", channel.ID)
			}
		}
		if !seen["notif-default"] || !seen["notif-webhook"] || !seen["notif-paused"] {
			t.Fatalf("missing synthetic channels: %v", seen)
		}
		return v
	}
	byID := func(v preferencesView) map[string]channelView {
		out := map[string]channelView{}
		for _, channel := range v.Channels {
			out[channel.ID] = channel
		}
		return out
	}
	expectChannel := func(channel channelView, name, kind string, paused bool, failures int, onlyNew bool, events map[string]bool) {
		t.Helper()
		if channel.Name != name || channel.Type != kind || channel.Paused != paused || channel.Failures != failures || channel.OnlyNew != onlyNew || !maps.Equal(channel.Events, events) {
			t.Fatalf("%s = %+v; want name=%q type=%q paused=%t failures=%d onlyNew=%t events=%v", channel.ID, channel, name, kind, paused, failures, onlyNew, events)
		}
	}

	device := bearer(e.issueToken(t, false))
	withoutScope := maps.Clone(first)
	delete(withoutScope, webScopeHeader)
	foreignOrigin := maps.Clone(first)
	foreignOrigin["Origin"] = "https://other.example"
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
		if r := e.request(t, http.MethodPost, path, map[string]string{}, tc.headers); r.Code != tc.status {
			t.Fatalf("%s POST: %d %s; want %d", tc.name, r.Code, r.Body, tc.status)
		}
	}

	initial := read(first)
	initialChannels := byID(initial)
	expectChannel(initialChannels["notif-default"], "Digest", "EMAIL", false, 0, true, defaults)
	expectChannel(initialChannels["notif-webhook"], "Webhook", "WEBHOOK", false, 0, false, expected(map[string]bool{"portal.withdrawn": false}))
	expectChannel(initialChannels["notif-paused"], "Phone", "NTFY", true, 10, false, expected(map[string]bool{"reply.arrived": true}))
	if other := read(second); !reflect.DeepEqual(other, initial) {
		t.Fatal("another browser read a different notification state")
	}
	checkPreserved()

	rev := initialChannels["notif-webhook"].Revision
	pausedRev := initialChannels["notif-paused"].Revision
	eventBody := func(id, revision, event string, on bool) map[string]any {
		return map[string]any{"id": id, "revision": revision, "confirm": true, "action": "event", "event": event, "on": on}
	}
	onlyNewBody := func(id, revision string, onlyNew bool) map[string]any {
		return map[string]any{"id": id, "revision": revision, "confirm": true, "action": "onlyNew", "onlyNew": onlyNew}
	}
	resumeBody := func(id, revision string) map[string]any {
		return map[string]any{"id": id, "revision": revision, "confirm": true, "action": "resume"}
	}
	post := func(headers map[string]string, key string, body any, want int, replay bool) {
		t.Helper()
		cloned := maps.Clone(headers)
		if key == "" {
			delete(cloned, "Idempotency-Key")
		} else {
			cloned["Idempotency-Key"] = key
		}
		r := e.request(t, http.MethodPost, path, body, cloned)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("POST notification preferences: status=%d replay=%q body=%s; want status=%d replay=%t", r.Code, r.Header().Get("Idempotency-Replayed"), r.Body, want, replay)
		}
	}

	noOrigin := maps.Clone(first)
	delete(noOrigin, "Origin")
	initialEvent := eventBody("notif-webhook", rev, "draft.ready", true)
	post(noOrigin, "notifications-no-origin-001", initialEvent, http.StatusForbidden, false)
	post(first, "", initialEvent, http.StatusBadRequest, false)
	post(first, "short-key", initialEvent, http.StatusBadRequest, false)
	post(first, "notifications key with spaces", initialEvent, http.StatusBadRequest, false)
	post(first, "notifications-stale-event-001", eventBody("notif-webhook", strings.Repeat("0", 64), "draft.ready", true), http.StatusConflict, false)
	post(first, "notifications-missing-channel-001", eventBody("notif-missing", rev, "draft.ready", true), http.StatusConflict, false)
	post(first, "notifications-stale-onlynew-001", onlyNewBody("notif-webhook", pausedRev, true), http.StatusConflict, false)
	post(first, "notifications-missing-resume-001", resumeBody("notif-missing", pausedRev), http.StatusConflict, false)
	post(first, "notifications-stale-resume-001", resumeBody("notif-paused", strings.Repeat("0", 64)), http.StatusConflict, false)
	post(first, "notifications-unpaused-resume-001", resumeBody("notif-webhook", rev), http.StatusConflict, false)

	validOnlyNew := onlyNewBody("notif-webhook", rev, true)
	validResume := resumeBody("notif-paused", pausedRev)
	invalidSeq := 0
	reject := func(name string, body any) {
		t.Helper()
		invalidSeq++
		headers := maps.Clone(first)
		headers["Idempotency-Key"] = fmt.Sprintf("notifications-invalid-%03d", invalidSeq)
		r := e.request(t, http.MethodPost, path, body, headers)
		if r.Code != http.StatusBadRequest || r.Header().Get("Idempotency-Replayed") != "" {
			t.Fatalf("%s: status=%d replay=%q body=%s", name, r.Code, r.Header().Get("Idempotency-Replayed"), r.Body)
		}
	}
	eventWith := func(changes map[string]any) map[string]any {
		out := maps.Clone(initialEvent)
		for key, value := range changes {
			out[key] = value
		}
		return out
	}
	eventWithout := func(key string) map[string]any {
		out := maps.Clone(initialEvent)
		delete(out, key)
		return out
	}
	onlyWith := func(changes map[string]any) map[string]any {
		out := maps.Clone(validOnlyNew)
		for key, value := range changes {
			out[key] = value
		}
		return out
	}
	onlyWithout := func(key string) map[string]any {
		out := maps.Clone(validOnlyNew)
		delete(out, key)
		return out
	}
	resumeWith := func(changes map[string]any) map[string]any {
		out := maps.Clone(validResume)
		for key, value := range changes {
			out[key] = value
		}
		return out
	}
	for _, tc := range []struct {
		name string
		body any
	}{
		{name: "malformed json", body: `{"revision":`},
		{name: "multiple json values", body: `{"id":"notif-webhook"} {}`},
		{name: "null body", body: `null`},
		{name: "array body", body: []any{}},
		{name: "empty object", body: map[string]any{}},
		{name: "missing id", body: eventWithout("id")},
		{name: "null id", body: eventWith(map[string]any{"id": nil})},
		{name: "empty id", body: eventWith(map[string]any{"id": ""})},
		{name: "whitespace id", body: eventWith(map[string]any{"id": " \t "})},
		{name: "non-string id", body: eventWith(map[string]any{"id": 7})},
		{name: "nul id", body: eventWith(map[string]any{"id": "notif\u0000webhook"})},
		{name: "overlong id", body: eventWith(map[string]any{"id": strings.Repeat("x", 101)})},
		{name: "missing revision", body: eventWithout("revision")},
		{name: "null revision", body: eventWith(map[string]any{"revision": nil})},
		{name: "malformed revision", body: eventWith(map[string]any{"revision": "not-a-revision"})},
		{name: "non-hex revision", body: eventWith(map[string]any{"revision": strings.Repeat("z", 64)})},
		{name: "uppercase revision", body: eventWith(map[string]any{"revision": strings.Repeat("A", 64)})},
		{name: "empty revision", body: eventWith(map[string]any{"revision": ""})},
		{name: "missing confirm", body: eventWithout("confirm")},
		{name: "null confirm", body: eventWith(map[string]any{"confirm": nil})},
		{name: "confirm false", body: eventWith(map[string]any{"confirm": false})},
		{name: "confirm wrong type", body: eventWith(map[string]any{"confirm": "true"})},
		{name: "duplicate confirmation", body: json.RawMessage(`{"id":"notif-webhook","revision":"` + rev + `","confirm":false,"confirm":true,"action":"event","event":"draft.ready","on":true}`)},
		{name: "unknown top-level field", body: eventWith(map[string]any{"extra": true})},
		{name: "missing action", body: eventWithout("action")},
		{name: "null action", body: eventWith(map[string]any{"action": nil})},
		{name: "empty action", body: eventWith(map[string]any{"action": ""})},
		{name: "non-string action", body: eventWith(map[string]any{"action": 7})},
		{name: "unknown action", body: eventWith(map[string]any{"action": "pause"})},
		{name: "event missing event", body: eventWithout("event")},
		{name: "event null event", body: eventWith(map[string]any{"event": nil})},
		{name: "event empty event", body: eventWith(map[string]any{"event": ""})},
		{name: "event unknown event", body: eventWith(map[string]any{"event": "future.event"})},
		{name: "event non-string event", body: eventWith(map[string]any{"event": 7})},
		{name: "event missing on", body: eventWithout("on")},
		{name: "event null on", body: eventWith(map[string]any{"on": nil})},
		{name: "event string on", body: eventWith(map[string]any{"on": "true"})},
		{name: "event number on", body: eventWith(map[string]any{"on": 1})},
		{name: "event extra onlyNew", body: eventWith(map[string]any{"onlyNew": true})},
		{name: "duplicate on", body: json.RawMessage(`{"id":"notif-webhook","revision":"` + rev + `","confirm":true,"action":"event","event":"draft.ready","on":false,"on":true}`)},
		{name: "onlyNew missing onlyNew", body: onlyWithout("onlyNew")},
		{name: "onlyNew null onlyNew", body: onlyWith(map[string]any{"onlyNew": nil})},
		{name: "onlyNew string onlyNew", body: onlyWith(map[string]any{"onlyNew": "true"})},
		{name: "onlyNew number onlyNew", body: onlyWith(map[string]any{"onlyNew": 1})},
		{name: "onlyNew extra event", body: onlyWith(map[string]any{"event": "draft.ready"})},
		{name: "onlyNew extra on", body: onlyWith(map[string]any{"on": true})},
		{name: "onlyNew extra field", body: onlyWith(map[string]any{"extra": true})},
		{name: "resume extra onlyNew", body: resumeWith(map[string]any{"onlyNew": true})},
		{name: "resume extra event", body: resumeWith(map[string]any{"event": "draft.ready"})},
		{name: "resume extra on", body: resumeWith(map[string]any{"on": false})},
		{name: "resume extra field", body: resumeWith(map[string]any{"extra": true})},
	} {
		reject(tc.name, tc.body)
	}

	if got := read(first); !reflect.DeepEqual(got, initial) {
		t.Fatal("rejected writes changed notification state")
	}
	if got := snapshot(channelRowQuery + ` ORDER BY "id"`); !reflect.DeepEqual(got, channelsBefore) {
		t.Fatal("rejected writes changed stored channels")
	}
	checkPreserved()

	eventKey := "notifications-event-001"
	post(first, eventKey, initialEvent, http.StatusNoContent, false)
	afterEvent := read(first)
	webhook1 := byID(afterEvent)["notif-webhook"]
	expectChannel(webhook1, "Webhook", "WEBHOOK", false, 0, false, expected(map[string]bool{"portal.withdrawn": false, "draft.ready": true}))
	if webhook1.Revision == rev {
		t.Fatal("event edit did not change webhook revision")
	}
	if events := storedEvents("notif-webhook"); events["draft.ready"] != true || events["future.event"] != true || events["future.off"] != false {
		t.Fatalf("stored webhook events = %v", events)
	}
	if !reflect.DeepEqual(channelRow("notif-paused"), pausedBefore) || !reflect.DeepEqual(channelRow("notif-default"), defaultBefore) {
		t.Fatal("webhook event edit changed another channel")
	}
	post(first, eventKey, eventBody("notif-webhook", webhook1.Revision, "draft.ready", false), http.StatusConflict, false)
	post(second, eventKey, initialEvent, http.StatusConflict, false)
	if got := read(first); !reflect.DeepEqual(got, afterEvent) {
		t.Fatal("conflicting event retry changed notification state")
	}
	post(first, eventKey, initialEvent, http.StatusNoContent, true)
	if got := read(first); !reflect.DeepEqual(got, afterEvent) {
		t.Fatal("exact event replay changed notification state")
	}
	checkPreserved()

	onlyKey := "notifications-onlynew-001"
	onlyStart := onlyNewBody("notif-webhook", webhook1.Revision, true)
	post(first, onlyKey, onlyStart, http.StatusNoContent, false)
	afterOnly := read(first)
	webhook2 := byID(afterOnly)["notif-webhook"]
	expectChannel(webhook2, "Webhook", "WEBHOOK", false, 0, true, expected(map[string]bool{"portal.withdrawn": false, "draft.ready": true}))
	if webhook2.Revision == webhook1.Revision {
		t.Fatal("onlyNew edit did not change webhook revision")
	}
	if events := storedEvents("notif-webhook"); events["future.event"] != true || events["future.off"] != false {
		t.Fatalf("onlyNew edit changed unknown events: %v", events)
	}
	if !reflect.DeepEqual(channelRow("notif-paused"), pausedBefore) || !reflect.DeepEqual(channelRow("notif-default"), defaultBefore) {
		t.Fatal("webhook onlyNew edit changed another channel")
	}
	post(first, onlyKey, onlyStart, http.StatusNoContent, true)
	post(first, onlyKey, onlyNewBody("notif-webhook", webhook2.Revision, false), http.StatusConflict, false)
	post(first, "notifications-onlynew-stale-001", onlyNewBody("notif-webhook", webhook1.Revision, false), http.StatusConflict, false)
	if got := read(first); !reflect.DeepEqual(got, afterOnly) {
		t.Fatal("rejected onlyNew writes changed notification state")
	}
	checkPreserved()

	webhookBeforeResume := channelRow("notif-webhook")
	resumeKey := "notifications-resume-001"
	resumeStart := resumeBody("notif-paused", pausedRev)
	post(first, resumeKey, resumeStart, http.StatusNoContent, false)
	afterResume := read(first)
	pausedAfterResume := byID(afterResume)["notif-paused"]
	expectChannel(pausedAfterResume, "Phone", "NTFY", false, 0, false, expected(map[string]bool{"reply.arrived": true}))
	if pausedAfterResume.Revision == pausedRev {
		t.Fatal("resume did not change paused channel revision")
	}
	var storedPausedAt any
	var storedFailures int
	if err := db.DB.QueryRow(testSQLParam(`SELECT "pausedAt","failuresInARow" FROM "NotificationChannel" WHERE id=?`), "notif-paused").Scan(&storedPausedAt, &storedFailures); err != nil || storedPausedAt != nil || storedFailures != 0 {
		t.Fatalf("resume did not clear pause and failures: pausedAt=%v failures=%d err=%v", storedPausedAt, storedFailures, err)
	}
	if !reflect.DeepEqual(channelRow("notif-webhook"), webhookBeforeResume) || !reflect.DeepEqual(channelRow("notif-default"), defaultBefore) {
		t.Fatal("resume changed another channel")
	}
	post(first, resumeKey, resumeStart, http.StatusNoContent, true)
	post(first, resumeKey, resumeBody("notif-paused", pausedAfterResume.Revision), http.StatusConflict, false)
	post(first, "notifications-resume-again-001", resumeBody("notif-paused", pausedAfterResume.Revision), http.StatusConflict, false)
	if got := read(first); !reflect.DeepEqual(got, afterResume) {
		t.Fatal("rejected resume writes changed notification state")
	}
	checkPreserved()

	webhookFinal := channelRow("notif-webhook")
	pausedFinal := channelRow("notif-paused")
	post(first, eventKey, initialEvent, http.StatusNoContent, true)
	final := read(first)
	if !reflect.DeepEqual(final, afterResume) {
		t.Fatal("late replay changed notification state")
	}
	if !reflect.DeepEqual(channelRow("notif-webhook"), webhookFinal) || !reflect.DeepEqual(channelRow("notif-paused"), pausedFinal) {
		t.Fatal("late replay changed stored channels")
	}
	if events := storedEvents("notif-webhook"); events["future.event"] != true || events["future.off"] != false || events["draft.ready"] != true {
		t.Fatalf("final webhook events = %v", events)
	}
	checkPreserved()

	if err := db.Store.EndWebSession(t.Context(), second[webScopeHeader]); err != nil {
		t.Fatal(err)
	}
	post(second, "notifications-revoked-001", eventBody("notif-webhook", byID(final)["notif-webhook"].Revision, "draft.ready", false), http.StatusUnauthorized, false)
}
