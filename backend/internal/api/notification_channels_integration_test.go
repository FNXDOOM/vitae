//go:build integration

package api

import (
	"database/sql"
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
	"github.com/FNXDOOM/vitae/backend/internal/secret"
)

func TestNotificationChannels(t *testing.T) {
	e, first, second := browserSettingsFixture(t)
	const path = "/api/browser/v1/notification-channels"
	web := domain.Identity{Web: true}
	if e.server.capabilities(web)["settings.notificationChannels"] {
		t.Fatal("disabled notification channels advertised")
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

	e.server.config.NotificationChannels = true
	if caps := e.server.capabilities(web); !caps["settings.notificationChannels"] || caps["settings.notifications"] || caps["settings.notificationLog"] {
		t.Fatal("unexpected notification channels capability", caps)
	}
	if e.server.capabilities(domain.Identity{})["settings.notificationChannels"] {
		t.Fatal("notification channels advertised to a non-browser identity")
	}

	db := e.database
	placeholder := db.JSONPlaceholder()
	base := db.Now.Add(-time.Hour)
	ts := func(value time.Time) string {
		return value.UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
	}
	created := ts(base)
	const (
		emailHost    = "smtp.seed-channels-marker.invalid"
		emailUser    = "seed-user-marker"
		emailFrom    = "seed-from-marker@example.invalid"
		emailTo      = "seed-to-marker@example.invalid"
		hookURL      = "https://hooks.seed-channels-marker.invalid/seed-path-marker"
		ntfyServer   = "https://ntfy.seed-channels-marker.invalid"
		ntfyTopic    = "seed-topic-marker"
		emailSecret  = "seed-email-secret-marker"
		hookSecret   = "seed-webhook-secret-marker"
		ntfySecret   = "seed-ntfy-secret-marker"
		unrelatedKey = "unrelatedChannelSettingMarker"
		unrelatedVal = "unrelated-channel-setting-marker"
	)
	encrypt := func(value string) string {
		t.Helper()
		envelope, err := secret.EncryptNotification(value, testSecret)
		if err != nil {
			t.Fatal(err)
		}
		return envelope
	}
	db.Exec(`INSERT INTO "NotificationChannel" ("id","type","name","config","secretEnc","sort","createdAt","updatedAt")
		VALUES (?, 'EMAIL', ?, `+placeholder+`, ?, 0, ?, ?)`,
		"chan-email", "Mail", `{"host":"`+emailHost+`","port":2525,"user":"`+emailUser+`","from":"`+emailFrom+`","to":"`+emailTo+`"}`, encrypt(emailSecret), created, created)
	db.Exec(`INSERT INTO "NotificationChannel" ("id","type","name","config","secretEnc","sort","createdAt","updatedAt")
		VALUES (?, 'WEBHOOK', ?, `+placeholder+`, ?, 1, ?, ?)`,
		"chan-hook", "Hook", `{"url":"`+hookURL+`"}`, encrypt(hookSecret), created, created)
	db.Exec(`INSERT INTO "NotificationChannel" ("id","type","name","config","secretEnc","sort","createdAt","updatedAt")
		VALUES (?, 'NTFY', ?, `+placeholder+`, ?, 2, ?, ?)`,
		"chan-ntfy", "Phone", `{"server":"`+ntfyServer+`","topic":"`+ntfyTopic+`"}`, encrypt(ntfySecret), created, created)
	db.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES (?,?,?)`, unrelatedKey, unrelatedVal, created)

	insertDelivery := func(id, channel, status string, attempts int) {
		t.Helper()
		var sentAt any
		if status == "SENT" {
			sentAt = created
		}
		db.Exec(`INSERT INTO "NotificationDelivery" ("id","channelId","event","message","status","attempts","nextAt","error","sentAt","createdAt","updatedAt")
			VALUES (?, ?, 'draft.ready', `+placeholder+`, ?, ?, ?, NULL, ?, ?, ?)`,
			id, channel, `{"title":"Synthetic","text":"Synthetic"}`, status, attempts, created, sentAt, created, created)
	}
	insertDelivery("del-email-1", "chan-email", "PENDING", 0)
	insertDelivery("del-email-2", "chan-email", "SENDING", 1)
	insertDelivery("del-email-3", "chan-email", "PENDING", 0)
	insertDelivery("del-email-4", "chan-email", "SENT", 1)
	insertDelivery("del-email-5", "chan-email", "FAILED", 4)
	insertDelivery("del-hook-1", "chan-hook", "SENT", 1)
	insertDelivery("del-hook-2", "chan-hook", "SENT", 1)
	insertDelivery("del-hook-3", "chan-hook", "FAILED", 4)

	type channelView struct {
		ID         string `json:"id"`
		Name       string `json:"name"`
		Type       string `json:"type"`
		Revision   string `json:"revision"`
		HasSecret  bool   `json:"hasSecret"`
		Deliveries int    `json:"deliveries"`
		Active     int    `json:"active"`
	}
	type listView struct {
		Revision string        `json:"revision"`
		Channels []channelView `json:"channels"`
	}
	private := []string{
		emailHost, "seed-user-marker", emailFrom, emailTo, hookURL, "/seed-path-marker", ntfyServer, ntfyTopic,
		emailSecret, hookSecret, ntfySecret, unrelatedVal,
		"created-email-secret-marker", "created-mail.seed-channels-marker.invalid", "created-mail-user-marker",
		"created-mail-from@example.invalid", "created-mail-to@example.invalid",
		"created-hook.seed-channels-marker.invalid", "/created-hook-path-marker",
		"created-ntfy.seed-channels-marker.invalid", "created-topic-marker",
		"updated-mail.seed-channels-marker.invalid", "updated-mail-user-marker",
		"updated-mail-from@example.invalid", "updated-mail-to@example.invalid",
		"changed-hook.seed-channels-marker.invalid", "/changed-hook-path-marker",
		"updated-ntfy.seed-channels-marker.invalid", "updated-topic-marker",
		"rotated-ntfy.seed-channels-marker.invalid", "rotated-topic-marker",
		"updated-ntfy-secret-marker", "updated-email-secret-marker",
	}
	checkPrivate := func(body string) {
		t.Helper()
		for _, marker := range private {
			if strings.Contains(body, marker) {
				t.Fatalf("response exposed private channel data %q: %s", marker, body)
			}
		}
	}
	validRevision := func(value string) bool {
		if len(value) != 64 || strings.ToLower(value) != value {
			return false
		}
		_, err := hex.DecodeString(value)
		return err == nil
	}
	read := func(headers map[string]string) listView {
		t.Helper()
		r := e.request(t, http.MethodGet, path, nil, headers)
		if r.Code != http.StatusOK {
			t.Fatalf("GET notification channels: %d %s", r.Code, r.Body)
		}
		body := r.Body.String()
		checkPrivate(body)
		var top map[string]json.RawMessage
		if err := json.Unmarshal([]byte(body), &top); err != nil {
			t.Fatalf("decode notification channels: %v; body %s", err, r.Body)
		}
		if len(top) != 2 || top["revision"] == nil || top["channels"] == nil {
			t.Fatalf("unexpected notification channels fields: %s", r.Body)
		}
		var rawChannels []map[string]json.RawMessage
		if err := json.Unmarshal(top["channels"], &rawChannels); err != nil {
			t.Fatalf("decode notification channels list: %v; body %s", err, r.Body)
		}
		allowed := map[string]bool{"id": true, "name": true, "type": true, "revision": true, "hasSecret": true, "deliveries": true, "active": true}
		for _, channel := range rawChannels {
			if len(channel) != len(allowed) {
				t.Fatalf("unexpected notification channel fields: %v", channel)
			}
			for field := range channel {
				if !allowed[field] {
					t.Fatalf("unexpected notification channel field %q", field)
				}
			}
		}
		view := decodeBody[listView](t, r)
		if !validRevision(view.Revision) {
			t.Fatalf("list revision = %q, want 64 lowercase hex characters", view.Revision)
		}
		if view.Channels == nil {
			t.Fatalf("null notification channels list: %s", r.Body)
		}
		for _, channel := range view.Channels {
			if channel.ID == "" || !validRevision(channel.Revision) {
				t.Fatalf("invalid channel summary: %+v", channel)
			}
		}
		return view
	}
	byID := func(view listView) map[string]channelView {
		out := make(map[string]channelView, len(view.Channels))
		for _, channel := range view.Channels {
			if _, duplicate := out[channel.ID]; duplicate {
				t.Fatalf("duplicate channel id %q", channel.ID)
			}
			out[channel.ID] = channel
		}
		return out
	}
	byName := func(view listView, name string) channelView {
		t.Helper()
		var found []channelView
		for _, channel := range view.Channels {
			if channel.Name == name {
				found = append(found, channel)
			}
		}
		if len(found) != 1 {
			t.Fatalf("channels named %q = %d: %+v", name, len(found), view.Channels)
		}
		return found[0]
	}
	expectChannel := func(got channelView, name, kind string, hasSecret bool, deliveries, active int) {
		t.Helper()
		if got.Name != name || got.Type != kind || got.HasSecret != hasSecret || got.Deliveries != deliveries || got.Active != active {
			t.Fatalf("channel %s = %+v; want name=%q type=%q hasSecret=%t deliveries=%d active=%d", got.ID, got, name, kind, hasSecret, deliveries, active)
		}
	}

	initial := read(first)
	if len(initial.Channels) != 3 {
		t.Fatalf("initial channels = %d, want 3: %+v", len(initial.Channels), initial.Channels)
	}
	initialByID := byID(initial)
	expectChannel(initialByID["chan-email"], "Mail", "EMAIL", true, 5, 3)
	expectChannel(initialByID["chan-hook"], "Hook", "WEBHOOK", true, 3, 0)
	expectChannel(initialByID["chan-ntfy"], "Phone", "NTFY", true, 0, 0)
	if other := read(second); !reflect.DeepEqual(other, initial) {
		t.Fatal("another browser read a different notification channels state")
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
			t.Fatalf("POST notification channels: status=%d replay=%q body=%s; want status=%d replay=%t", r.Code, r.Header().Get("Idempotency-Replayed"), r.Body, want, replay)
		}
		checkPrivate(r.Body.String())
		if want == http.StatusNoContent && r.Body.Len() != 0 {
			t.Fatalf("204 notification channels response had a body: %q", r.Body.String())
		}
	}

	emailConfig := func(host, user, from, to string) map[string]any {
		return map[string]any{"host": host, "port": 2525, "user": user, "from": from, "to": to}
	}
	webhookConfig := func(url string) map[string]any { return map[string]any{"url": url} }
	ntfyConfig := func(server, topic string) map[string]any {
		return map[string]any{"server": server, "topic": topic}
	}
	secretKeep := map[string]any{"action": "keep"}
	secretClear := map[string]any{"action": "clear"}
	secretSet := func(value string) map[string]any { return map[string]any{"action": "set", "value": value} }
	with := func(base map[string]any, changes map[string]any) map[string]any {
		out := maps.Clone(base)
		for key, value := range changes {
			out[key] = value
		}
		return out
	}
	without := func(base map[string]any, key string) map[string]any {
		out := maps.Clone(base)
		delete(out, key)
		return out
	}

	createdEmailConfig := emailConfig("created-mail.seed-channels-marker.invalid", "created-mail-user-marker", "created-mail-from@example.invalid", "created-mail-to@example.invalid")
	createEmail := map[string]any{
		"action": "create", "revision": initial.Revision, "confirm": true, "type": "EMAIL",
		"name": "Created Email", "config": createdEmailConfig, "secret": secretSet("created-email-secret-marker"),
	}
	createHook := map[string]any{
		"action": "create", "revision": initial.Revision, "confirm": true, "type": "WEBHOOK",
		"name": "Created Hook", "config": webhookConfig("https://created-hook.seed-channels-marker.invalid/created-hook-path-marker"), "secret": secretKeep,
	}
	createNtfy := map[string]any{
		"action": "create", "revision": initial.Revision, "confirm": true, "type": "NTFY",
		"name": "Created Ntfy", "config": ntfyConfig("https://created-ntfy.seed-channels-marker.invalid", "created-topic-marker"), "secret": secretClear,
	}
	updatedEmailConfig := emailConfig("updated-mail.seed-channels-marker.invalid", "updated-mail-user-marker", "updated-mail-from@example.invalid", "updated-mail-to@example.invalid")
	updateEmail := map[string]any{
		"action": "update", "id": "chan-email", "revision": initialByID["chan-email"].Revision, "confirm": true,
		"name": "Renamed Mail", "config": updatedEmailConfig, "secret": secretKeep,
	}
	updateHook := map[string]any{
		"action": "update", "id": "chan-hook", "revision": initialByID["chan-hook"].Revision, "confirm": true,
		"name": "Hook", "secret": secretKeep,
	}
	deleteHook := map[string]any{
		"action": "delete", "id": "chan-hook", "revision": initialByID["chan-hook"].Revision, "confirm": true,
	}

	noOrigin := maps.Clone(first)
	delete(noOrigin, "Origin")
	post(noOrigin, "channels-no-origin-001", createEmail, http.StatusForbidden, false)
	post(first, "", createEmail, http.StatusBadRequest, false)
	post(first, "short-key", createEmail, http.StatusBadRequest, false)
	post(first, "channels key with spaces", createEmail, http.StatusBadRequest, false)
	if r := e.request(t, http.MethodGet, path+"?limit=1", nil, first); r.Code != http.StatusBadRequest || r.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("GET with query: %d %s", r.Code, r.Body)
	}
	queryHeaders := maps.Clone(first)
	queryHeaders["Idempotency-Key"] = "channels-query-001"
	if r := e.request(t, http.MethodPost, path+"?limit=1", createEmail, queryHeaders); r.Code != http.StatusBadRequest || r.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("POST with query: %d %s", r.Code, r.Body)
	}

	invalidSeq := 0
	reject := func(name string, body any) {
		t.Helper()
		invalidSeq++
		headers := maps.Clone(first)
		headers["Idempotency-Key"] = fmt.Sprintf("channels-invalid-%03d", invalidSeq)
		r := e.request(t, http.MethodPost, path, body, headers)
		if r.Code != http.StatusBadRequest || r.Header().Get("Idempotency-Replayed") != "" {
			t.Fatalf("%s: status=%d replay=%q body=%s", name, r.Code, r.Header().Get("Idempotency-Replayed"), r.Body)
		}
		checkPrivate(r.Body.String())
	}
	for _, tc := range []struct {
		name string
		body any
	}{
		{name: "malformed json", body: `{"action":`},
		{name: "multiple json values", body: `{"action":"create"} {}`},
		{name: "null body", body: `null`},
		{name: "array body", body: `[]`},
		{name: "empty object", body: map[string]any{}},
		{name: "duplicate field", body: `{"action":"delete","id":"chan-hook","revision":"` + initialByID["chan-hook"].Revision + `","confirm":false,"confirm":true}`},
		{name: "unknown top-level field", body: with(createEmail, map[string]any{"extra": true})},
		{name: "missing action", body: without(createEmail, "action")},
		{name: "non-string action", body: with(createEmail, map[string]any{"action": 7})},
		{name: "unknown action", body: with(createEmail, map[string]any{"action": "rename"})},
		{name: "missing confirm", body: without(createEmail, "confirm")},
		{name: "confirm false", body: with(createEmail, map[string]any{"confirm": false})},
		{name: "confirm wrong type", body: with(createEmail, map[string]any{"confirm": "true"})},
		{name: "missing revision", body: without(createEmail, "revision")},
		{name: "null revision", body: with(createEmail, map[string]any{"revision": nil})},
		{name: "malformed revision", body: with(createEmail, map[string]any{"revision": "not-a-revision"})},
		{name: "non-hex revision", body: with(createEmail, map[string]any{"revision": strings.Repeat("z", 64)})},
		{name: "uppercase revision", body: with(createEmail, map[string]any{"revision": strings.Repeat("A", 64)})},
		{name: "create missing type", body: without(createEmail, "type")},
		{name: "create unknown type", body: with(createEmail, map[string]any{"type": "SMS"})},
		{name: "create lowercase type", body: with(createEmail, map[string]any{"type": "email"})},
		{name: "create type config mismatch", body: with(createEmail, map[string]any{"type": "WEBHOOK"})},
		{name: "create missing name", body: without(createEmail, "name")},
		{name: "create blank name", body: with(createEmail, map[string]any{"name": " \t "})},
		{name: "create non-string name", body: with(createEmail, map[string]any{"name": 7})},
		{name: "create overlong name", body: with(createEmail, map[string]any{"name": strings.Repeat("x", 61)})},
		{name: "create control name", body: with(createEmail, map[string]any{"name": "Mail\u0007"})},
		{name: "create missing config", body: without(createEmail, "config")},
		{name: "create null config", body: with(createEmail, map[string]any{"config": nil})},
		{name: "create array config", body: with(createEmail, map[string]any{"config": []any{}})},
		{name: "create missing secret", body: without(createEmail, "secret")},
		{name: "create null secret", body: with(createEmail, map[string]any{"secret": nil})},
		{name: "create empty secret", body: with(createEmail, map[string]any{"secret": map[string]any{}})},
		{name: "secret unknown action", body: with(createEmail, map[string]any{"secret": map[string]any{"action": "remove"}})},
		{name: "secret keep with value", body: with(createEmail, map[string]any{"secret": map[string]any{"action": "keep", "value": "x"}})},
		{name: "secret clear with extra", body: with(createEmail, map[string]any{"secret": map[string]any{"action": "clear", "extra": true}})},
		{name: "secret set missing value", body: with(createEmail, map[string]any{"secret": map[string]any{"action": "set"}})},
		{name: "secret set blank value", body: with(createEmail, map[string]any{"secret": map[string]any{"action": "set", "value": " \t "}})},
		{name: "secret set non-string value", body: with(createEmail, map[string]any{"secret": map[string]any{"action": "set", "value": 7}})},
		{name: "secret set overlong value", body: with(createEmail, map[string]any{"secret": map[string]any{"action": "set", "value": strings.Repeat("x", 1001)}})},
		{name: "webhook create secret set", body: with(createEmail, map[string]any{"type": "WEBHOOK", "config": webhookConfig("https://hook.example.invalid/hook"), "secret": secretSet("not-allowed")})},
		{name: "webhook create secret clear", body: with(createEmail, map[string]any{"type": "WEBHOOK", "config": webhookConfig("https://hook.example.invalid/hook"), "secret": secretClear})},
		{name: "email missing to", body: with(createEmail, map[string]any{"config": without(createdEmailConfig, "to")})},
		{name: "email extra field", body: with(createEmail, map[string]any{"config": with(createdEmailConfig, map[string]any{"extra": true})})},
		{name: "email port string", body: with(createEmail, map[string]any{"config": with(createdEmailConfig, map[string]any{"port": "2525"})})},
		{name: "email port float", body: with(createEmail, map[string]any{"config": with(createdEmailConfig, map[string]any{"port": 25.5})})},
		{name: "email port zero", body: with(createEmail, map[string]any{"config": with(createdEmailConfig, map[string]any{"port": 0})})},
		{name: "email port too high", body: with(createEmail, map[string]any{"config": with(createdEmailConfig, map[string]any{"port": 65536})})},
		{name: "email blank host", body: with(createEmail, map[string]any{"config": with(createdEmailConfig, map[string]any{"host": " "})})},
		{name: "email host URL", body: with(createEmail, map[string]any{"config": with(createdEmailConfig, map[string]any{"host": "https://smtp.example.invalid"})})},
		{name: "email invalid from", body: with(createEmail, map[string]any{"config": with(createdEmailConfig, map[string]any{"from": "not-an-email"})})},
		{name: "email invalid to", body: with(createEmail, map[string]any{"config": with(createdEmailConfig, map[string]any{"to": "missing@tld"})})},
		{name: "webhook http url", body: with(createEmail, map[string]any{"type": "WEBHOOK", "config": webhookConfig("http://hooks.example.invalid/hook"), "secret": secretKeep})},
		{name: "webhook missing scheme", body: with(createEmail, map[string]any{"type": "WEBHOOK", "config": webhookConfig("hooks.example.invalid/hook"), "secret": secretKeep})},
		{name: "webhook userinfo url", body: with(createEmail, map[string]any{"type": "WEBHOOK", "config": webhookConfig("https://user:pass@hooks.example.invalid/hook"), "secret": secretKeep})},
		{name: "webhook missing url", body: with(createEmail, map[string]any{"type": "WEBHOOK", "config": map[string]any{"url": nil}, "secret": secretKeep})},
		{name: "webhook extra field", body: with(createEmail, map[string]any{"type": "WEBHOOK", "config": with(webhookConfig("https://hooks.example.invalid/hook"), map[string]any{"extra": true}), "secret": secretKeep})},
		{name: "ntfy http server", body: with(createEmail, map[string]any{"type": "NTFY", "config": ntfyConfig("http://ntfy.example.invalid", "topic"), "secret": secretClear})},
		{name: "ntfy missing scheme", body: with(createEmail, map[string]any{"type": "NTFY", "config": ntfyConfig("ntfy.example.invalid", "topic"), "secret": secretClear})},
		{name: "ntfy blank topic", body: with(createEmail, map[string]any{"type": "NTFY", "config": ntfyConfig("https://ntfy.example.invalid", ""), "secret": secretClear})},
		{name: "ntfy invalid topic", body: with(createEmail, map[string]any{"type": "NTFY", "config": ntfyConfig("https://ntfy.example.invalid", "bad topic!"), "secret": secretClear})},
		{name: "ntfy overlong topic", body: with(createEmail, map[string]any{"type": "NTFY", "config": ntfyConfig("https://ntfy.example.invalid", strings.Repeat("a", 65)), "secret": secretClear})},
		{name: "ntfy missing topic", body: with(createEmail, map[string]any{"type": "NTFY", "config": map[string]any{"server": "https://ntfy.example.invalid"}, "secret": secretClear})},
		{name: "ntfy extra field", body: with(createEmail, map[string]any{"type": "NTFY", "config": with(ntfyConfig("https://ntfy.example.invalid", "topic"), map[string]any{"extra": true}), "secret": secretClear})},
		{name: "update missing id", body: without(updateEmail, "id")},
		{name: "update blank id", body: with(updateEmail, map[string]any{"id": " \t "})},
		{name: "update NUL id", body: with(updateEmail, map[string]any{"id": "chan\u0000email"})},
		{name: "update overlong id", body: with(updateEmail, map[string]any{"id": strings.Repeat("x", 101)})},
		{name: "update malformed revision", body: with(updateEmail, map[string]any{"revision": "bad"})},
		{name: "update confirm false", body: with(updateEmail, map[string]any{"confirm": false})},
		{name: "update missing name", body: without(updateEmail, "name")},
		{name: "update blank name", body: with(updateEmail, map[string]any{"name": " \t "})},
		{name: "update overlong name", body: with(updateEmail, map[string]any{"name": strings.Repeat("x", 61)})},
		{name: "update missing secret", body: without(updateEmail, "secret")},
		{name: "update null secret", body: with(updateEmail, map[string]any{"secret": nil})},
		{name: "update secret keep with value", body: with(updateEmail, map[string]any{"secret": map[string]any{"action": "keep", "value": "x"}})},
		{name: "update secret unknown action", body: with(updateEmail, map[string]any{"secret": map[string]any{"action": "remove"}})},
		{name: "update secret set blank", body: with(updateEmail, map[string]any{"secret": map[string]any{"action": "set", "value": " \t "}})},
		{name: "update extra type", body: with(updateEmail, map[string]any{"type": "EMAIL"})},
		{name: "update extra field", body: with(updateEmail, map[string]any{"extra": true})},
		{name: "update config missing to", body: with(updateEmail, map[string]any{"config": without(updatedEmailConfig, "to")})},
		{name: "update http config", body: with(updateEmail, map[string]any{"config": webhookConfig("http://hooks.example.invalid/hook")})},
		{name: "update webhook clear", body: with(updateHook, map[string]any{"secret": secretClear})},
		{name: "update webhook set", body: with(updateHook, map[string]any{"config": webhookConfig("https://changed-hook.seed-channels-marker.invalid/changed-hook-path-marker"), "secret": secretSet("not-allowed")})},
		{name: "update cross-type config", body: with(updateEmail, map[string]any{"config": ntfyConfig("https://ntfy.example.invalid", "topic")})},
		{name: "delete missing id", body: without(deleteHook, "id")},
		{name: "delete blank id", body: with(deleteHook, map[string]any{"id": " \t "})},
		{name: "delete malformed revision", body: with(deleteHook, map[string]any{"revision": "bad"})},
		{name: "delete uppercase revision", body: with(deleteHook, map[string]any{"revision": strings.Repeat("A", 64)})},
		{name: "delete confirm false", body: with(deleteHook, map[string]any{"confirm": false})},
		{name: "delete extra name", body: with(deleteHook, map[string]any{"name": "Hook"})},
		{name: "delete extra secret", body: with(deleteHook, map[string]any{"secret": secretKeep})},
		{name: "delete extra config", body: with(deleteHook, map[string]any{"config": webhookConfig("https://hooks.example.invalid/hook")})},
		{name: "delete extra field", body: with(deleteHook, map[string]any{"extra": true})},
	} {
		reject(tc.name, tc.body)
	}
	if got := read(first); !reflect.DeepEqual(got, initial) {
		t.Fatal("rejected writes changed notification channels")
	}

	post(first, "channels-stale-create-zero-001", with(createEmail, map[string]any{"revision": strings.Repeat("0", 64)}), http.StatusConflict, false)
	post(first, "channels-stale-create-other-001", with(createEmail, map[string]any{"revision": strings.Repeat("a", 64)}), http.StatusConflict, false)
	post(first, "channels-update-stale-001", with(updateEmail, map[string]any{"revision": strings.Repeat("0", 64)}), http.StatusConflict, false)
	post(first, "channels-update-missing-001", with(updateEmail, map[string]any{"id": "chan-missing"}), http.StatusConflict, false)
	post(first, "channels-update-wrong-rev-001", with(updateEmail, map[string]any{"revision": initialByID["chan-hook"].Revision}), http.StatusConflict, false)
	post(first, "channels-delete-stale-001", with(deleteHook, map[string]any{"revision": strings.Repeat("0", 64)}), http.StatusConflict, false)
	post(first, "channels-delete-missing-001", with(deleteHook, map[string]any{"id": "chan-missing"}), http.StatusConflict, false)
	if got := read(first); !reflect.DeepEqual(got, initial) {
		t.Fatal("conflicting writes changed notification channels")
	}

	storedChannel := func(id string) (string, sql.NullString) {
		t.Helper()
		var config string
		var credential sql.NullString
		if err := db.DB.QueryRow(testSQLParam(`SELECT config,"secretEnc" FROM "NotificationChannel" WHERE id=?`), id).Scan(&config, &credential); err != nil {
			t.Fatalf("read stored channel %s: %v", id, err)
		}
		return config, credential
	}
	expectConfig := func(id string, want map[string]any) {
		t.Helper()
		raw, _ := storedChannel(id)
		encoded, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}
		var got, expected map[string]any
		if json.Unmarshal([]byte(raw), &got) != nil || json.Unmarshal(encoded, &expected) != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("stored config for %s = %s; want %v", id, raw, want)
		}
	}
	countRows := func(query string, args ...any) int {
		t.Helper()
		var count int
		if err := db.DB.QueryRow(testSQLParam(query), args...).Scan(&count); err != nil {
			t.Fatalf("count query: %v", err)
		}
		return count
	}

	createdEmailKey := "channels-create-email-001"
	post(first, createdEmailKey, createEmail, http.StatusNoContent, false)
	afterEmail := read(first)
	if afterEmail.Revision == initial.Revision {
		t.Fatal("create did not change list revision")
	}
	createdEmail := byName(afterEmail, "Created Email")
	expectChannel(createdEmail, "Created Email", "EMAIL", true, 0, 0)
	expectConfig(createdEmail.ID, createdEmailConfig)
	if _, credential := storedChannel(createdEmail.ID); !credential.Valid || credential.String == "created-email-secret-marker" || strings.Contains(credential.String, "created-email-secret-marker") || !strings.HasPrefix(credential.String, "v1.") {
		t.Fatal("created email credential was missing, plaintext or not encrypted")
	} else {
		private = append(private, credential.String)
	}
	post(first, createdEmailKey, createEmail, http.StatusNoContent, true)
	if got := read(first); !reflect.DeepEqual(got, afterEmail) {
		t.Fatal("create replay changed notification channels")
	}
	post(second, createdEmailKey, createEmail, http.StatusConflict, false)
	post(first, createdEmailKey, with(createEmail, map[string]any{"revision": afterEmail.Revision}), http.StatusConflict, false)
	if got := read(first); !reflect.DeepEqual(got, afterEmail) {
		t.Fatal("conflicting create retry changed notification channels")
	}

	post(first, "channels-create-stale-001", createHook, http.StatusConflict, false)
	createHook = with(createHook, map[string]any{"revision": afterEmail.Revision})
	hookKey := "channels-create-hook-001"
	post(first, hookKey, createHook, http.StatusNoContent, false)
	afterHook := read(first)
	createdHook := byName(afterHook, "Created Hook")
	expectChannel(createdHook, "Created Hook", "WEBHOOK", true, 0, 0)
	expectConfig(createdHook.ID, webhookConfig("https://created-hook.seed-channels-marker.invalid/created-hook-path-marker"))
	_, hookCredential := storedChannel(createdHook.ID)
	if !hookCredential.Valid {
		t.Fatal("created webhook has no generated credential")
	}
	if key, err := secret.ReadWebhookKey(hookCredential.String, testSecret); err != nil || !strings.HasPrefix(key, "whsec_") || len(key) != 49 {
		t.Fatalf("created webhook credential is not a generated signing key: %v", err)
	}
	private = append(private, hookCredential.String)

	ntfyKey := "channels-create-ntfy-001"
	post(first, ntfyKey, createNtfy, http.StatusConflict, false)
	createNtfy = with(createNtfy, map[string]any{"revision": afterHook.Revision})
	post(first, ntfyKey, createNtfy, http.StatusNoContent, false)
	afterCreate := read(first)
	if len(afterCreate.Channels) != 6 {
		t.Fatalf("channels after creates = %d, want 6", len(afterCreate.Channels))
	}
	createdNtfy := byName(afterCreate, "Created Ntfy")
	expectChannel(createdNtfy, "Created Ntfy", "NTFY", false, 0, 0)
	expectConfig(createdNtfy.ID, ntfyConfig("https://created-ntfy.seed-channels-marker.invalid", "created-topic-marker"))
	if _, credential := storedChannel(createdNtfy.ID); credential.Valid {
		t.Fatal("created ntfy with clear secret stored a credential")
	}
	afterCreateByID := byID(afterCreate)
	for _, id := range []string{"chan-email", "chan-hook", "chan-ntfy"} {
		if afterCreateByID[id] != initialByID[id] {
			t.Fatalf("create changed seeded channel %s: %+v", id, afterCreateByID[id])
		}
	}

	hookCurrent := afterCreateByID["chan-hook"]
	_, hookSecretBefore := storedChannel("chan-hook")
	changedHookConfig := webhookConfig("https://changed-hook.seed-channels-marker.invalid/changed-hook-path-marker")
	hookUpdateKey := "channels-update-hook-001"
	hookUpdate := map[string]any{
		"action": "update", "id": "chan-hook", "revision": hookCurrent.Revision, "confirm": true,
		"name": "Hook", "config": changedHookConfig, "secret": secretKeep,
	}
	post(first, hookUpdateKey, hookUpdate, http.StatusNoContent, false)
	afterHookUpdate := read(first)
	hookAfter := byID(afterHookUpdate)["chan-hook"]
	if hookAfter.Revision == hookCurrent.Revision || hookAfter.Name != "Hook" || !hookAfter.HasSecret || hookAfter.Deliveries != 3 || hookAfter.Active != 0 {
		t.Fatalf("updated webhook = %+v", hookAfter)
	}
	expectConfig("chan-hook", changedHookConfig)
	if _, credential := storedChannel("chan-hook"); credential != hookSecretBefore {
		t.Fatal("webhook config update with keep changed its generated credential")
	}
	post(first, "channels-update-hook-stale-001", with(hookUpdate, map[string]any{"name": "Stale Hook"}), http.StatusConflict, false)
	if got := read(first); !reflect.DeepEqual(got, afterHookUpdate) {
		t.Fatal("stale webhook update changed notification channels")
	}

	ntfyCurrent := byID(afterHookUpdate)["chan-ntfy"]
	_, ntfySecretBefore := storedChannel("chan-ntfy")
	updatedNtfyConfig := ntfyConfig("https://updated-ntfy.seed-channels-marker.invalid", "updated-topic-marker")
	ntfyReplace := map[string]any{
		"action": "update", "id": "chan-ntfy", "revision": ntfyCurrent.Revision, "confirm": true,
		"name": "Phone", "config": updatedNtfyConfig, "secret": secretKeep,
	}
	post(first, "channels-ntfy-keep-conflict-001", ntfyReplace, http.StatusConflict, false)
	if got := read(first); !reflect.DeepEqual(got, afterHookUpdate) {
		t.Fatal("replacing config with keep changed a credentialed non-webhook channel")
	}
	ntfySetKey := "channels-ntfy-set-001"
	ntfySet := with(ntfyReplace, map[string]any{"secret": secretSet("updated-ntfy-secret-marker")})
	post(first, ntfySetKey, ntfySet, http.StatusNoContent, false)
	afterNtfySet := read(first)
	ntfyAfterSet := byID(afterNtfySet)["chan-ntfy"]
	if ntfyAfterSet.Revision == ntfyCurrent.Revision || ntfyAfterSet.Name != "Phone" || ntfyAfterSet.Type != "NTFY" || !ntfyAfterSet.HasSecret || ntfyAfterSet.Deliveries != 0 || ntfyAfterSet.Active != 0 {
		t.Fatalf("updated ntfy = %+v", ntfyAfterSet)
	}
	expectConfig("chan-ntfy", updatedNtfyConfig)
	if _, credential := storedChannel("chan-ntfy"); !credential.Valid || credential == ntfySecretBefore || credential.String == "updated-ntfy-secret-marker" || strings.Contains(credential.String, "updated-ntfy-secret-marker") {
		t.Fatal("ntfy credential update was not encrypted or unchanged")
	} else {
		private = append(private, credential.String)
	}

	ntfyClearKey := "channels-ntfy-clear-001"
	ntfyClear := map[string]any{"action": "update", "id": "chan-ntfy", "revision": ntfyAfterSet.Revision, "confirm": true, "name": "Phone", "secret": secretClear}
	post(first, ntfyClearKey, ntfyClear, http.StatusNoContent, false)
	afterNtfyClear := read(first)
	ntfyAfterClear := byID(afterNtfyClear)["chan-ntfy"]
	if ntfyAfterClear.Revision == ntfyAfterSet.Revision || ntfyAfterClear.Name != "Phone" || ntfyAfterClear.HasSecret {
		t.Fatalf("cleared ntfy = %+v", ntfyAfterClear)
	}
	expectConfig("chan-ntfy", updatedNtfyConfig)
	if _, credential := storedChannel("chan-ntfy"); credential.Valid {
		t.Fatal("cleared ntfy retained a stored credential")
	}

	rotatedNtfyConfig := ntfyConfig("https://rotated-ntfy.seed-channels-marker.invalid", "rotated-topic-marker")
	ntfyRotate := map[string]any{
		"action": "update", "id": "chan-ntfy", "revision": ntfyAfterClear.Revision, "confirm": true,
		"name": "Phone Updated", "config": rotatedNtfyConfig, "secret": secretKeep,
	}
	post(first, "channels-ntfy-replace-keep-001", ntfyRotate, http.StatusNoContent, false)
	afterNtfyRotate := read(first)
	ntfyAfterRotate := byID(afterNtfyRotate)["chan-ntfy"]
	if ntfyAfterRotate.Name != "Phone Updated" || ntfyAfterRotate.HasSecret || ntfyAfterRotate.Revision == ntfyAfterClear.Revision || ntfyAfterRotate.Deliveries != 0 || ntfyAfterRotate.Active != 0 {
		t.Fatalf("credentialless ntfy update = %+v", ntfyAfterRotate)
	}
	expectConfig("chan-ntfy", rotatedNtfyConfig)

	emailCurrent := byID(afterNtfyRotate)["chan-email"]
	emailConfigBefore, emailSecretBefore := storedChannel("chan-email")
	emailRenameKey := "channels-email-rename-001"
	emailRename := map[string]any{"action": "update", "id": "chan-email", "revision": emailCurrent.Revision, "confirm": true, "name": "Mail Renamed", "secret": secretKeep}
	post(first, emailRenameKey, emailRename, http.StatusNoContent, false)
	afterRename := read(first)
	emailRenamed := byID(afterRename)["chan-email"]
	if emailRenamed.Name != "Mail Renamed" || emailRenamed.Revision == emailCurrent.Revision || !emailRenamed.HasSecret || emailRenamed.Deliveries != 5 || emailRenamed.Active != 3 {
		t.Fatalf("renamed email = %+v", emailRenamed)
	}
	emailConfigAfter, emailSecretAfter := storedChannel("chan-email")
	if emailConfigAfter != emailConfigBefore || emailSecretAfter != emailSecretBefore {
		t.Fatal("email rename changed its destination or credential")
	}
	activeConfig := map[string]any{"action": "update", "id": "chan-email", "revision": emailRenamed.Revision, "confirm": true, "name": "Mail Renamed", "config": updatedEmailConfig, "secret": secretKeep}
	activeSet := with(activeConfig, map[string]any{"secret": secretSet("updated-email-secret-marker")})
	activeClear := map[string]any{"action": "update", "id": "chan-email", "revision": emailRenamed.Revision, "confirm": true, "name": "Mail Renamed", "secret": secretClear}
	activeDelete := map[string]any{"action": "delete", "id": "chan-email", "revision": emailRenamed.Revision, "confirm": true}
	post(first, "channels-email-active-config-001", activeConfig, http.StatusConflict, false)
	post(first, "channels-email-active-set-001", activeSet, http.StatusConflict, false)
	post(first, "channels-email-active-clear-001", activeClear, http.StatusConflict, false)
	post(first, "channels-email-active-delete-001", activeDelete, http.StatusConflict, false)
	if got := read(first); !reflect.DeepEqual(got, afterRename) {
		t.Fatal("active delivery blockers changed notification channels")
	}

	db.Exec(`UPDATE "NotificationDelivery" SET status='SENT',"sentAt"=?,"updatedAt"=? WHERE "channelId"=? AND status IN ('PENDING','SENDING')`, created, created, "chan-email")
	afterComplete := read(first)
	emailCompleted := byID(afterComplete)["chan-email"]
	if emailCompleted.Revision == emailRenamed.Revision || emailCompleted.Deliveries != 5 || emailCompleted.Active != 0 {
		t.Fatalf("completed email = %+v", emailCompleted)
	}
	emailDeleteKey := "channels-delete-email-001"
	emailDelete := map[string]any{"action": "delete", "id": "chan-email", "revision": emailCompleted.Revision, "confirm": true}
	post(first, emailDeleteKey, emailDelete, http.StatusNoContent, false)
	afterDelete := read(first)
	if _, ok := byID(afterDelete)["chan-email"]; ok {
		t.Fatal("deleted email still listed")
	}
	if afterDelete.Revision == afterComplete.Revision {
		t.Fatal("delete did not change list revision")
	}
	if countRows(`SELECT COUNT(*) FROM "NotificationChannel" WHERE id=?`, "chan-email") != 0 {
		t.Fatal("deleted channel row remains")
	}
	if countRows(`SELECT COUNT(*) FROM "NotificationDelivery" WHERE "channelId"=?`, "chan-email") != 0 {
		t.Fatal("deleting the channel did not cascade its deliveries")
	}
	if countRows(`SELECT COUNT(*) FROM "NotificationDelivery"`) != 3 {
		t.Fatal("deleting one channel changed another channel's deliveries")
	}
	post(first, emailDeleteKey, emailDelete, http.StatusNoContent, true)
	if got := read(first); !reflect.DeepEqual(got, afterDelete) {
		t.Fatal("delete replay changed notification channels")
	}
	post(second, emailDeleteKey, emailDelete, http.StatusConflict, false)
	post(first, emailDeleteKey, with(emailDelete, map[string]any{"revision": strings.Repeat("0", 64)}), http.StatusConflict, false)
	post(first, "channels-delete-email-stale-001", emailDelete, http.StatusConflict, false)
	if got := read(first); !reflect.DeepEqual(got, afterDelete) {
		t.Fatal("conflicting delete retries changed notification channels")
	}

	post(first, createdEmailKey, createEmail, http.StatusNoContent, true)
	post(first, hookUpdateKey, hookUpdate, http.StatusNoContent, true)
	post(first, ntfySetKey, ntfySet, http.StatusNoContent, true)
	post(first, emailRenameKey, emailRename, http.StatusNoContent, true)
	final := read(first)
	if !reflect.DeepEqual(final, afterDelete) {
		t.Fatal("late replay changed notification channels")
	}

	var settingValue string
	if err := db.DB.QueryRow(testSQLParam(`SELECT value FROM "Setting" WHERE "key"=?`), unrelatedKey).Scan(&settingValue); err != nil || settingValue != unrelatedVal {
		t.Fatalf("unrelated setting changed: %q, %v", settingValue, err)
	}
	if err := db.Store.EndWebSession(t.Context(), second[webScopeHeader]); err != nil {
		t.Fatal(err)
	}
	if r := e.request(t, http.MethodGet, path, nil, second); r.Code != http.StatusUnauthorized {
		t.Fatalf("revoked browser GET: %d %s", r.Code, r.Body)
	}
	post(second, "channels-revoked-001", with(createEmail, map[string]any{"revision": final.Revision}), http.StatusUnauthorized, false)
}
