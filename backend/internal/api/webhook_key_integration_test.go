//go:build integration

package api

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/secret"
)

func TestWebhookKey(t *testing.T) {
	e, first, second := browserSettingsFixture(t)
	db := e.database
	const path = "/api/browser/v1/webhook-key"
	const rotate = path + "/rotate"
	const key = "webhook-rotation-fixture"
	web := domain.Identity{Web: true}
	e.server.config.NotificationPreferences = true
	if e.server.capabilities(web)["settings.webhookKeys"] {
		t.Fatal("default on")
	}
	for _, route := range []string{path, rotate} {
		if r := e.request(t, "POST", route, nil, nil); r.Code != 404 {
			t.Fatal("disabled", r.Code)
		}
	}
	e.server.config.WebhookKeys = true
	if !e.server.capabilities(web)["settings.webhookKeys"] || e.server.capabilities(domain.Identity{})["settings.webhookKeys"] {
		t.Fatal("capability")
	}
	envelope, err := secret.NewWebhookEnvelope(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"WEBHOOK", "NTFY", "EMAIL"} {
		db.Exec(`INSERT INTO "NotificationChannel" (id,type,name,config,"secretEnc","updatedAt") VALUES (?,?,?,'{}',?,?)`, kind, kind, kind, envelope, db.Now)
	}
	review := func(id string) domain.WebhookReview {
		t.Helper()
		r := e.request(t, "GET", "/api/browser/v1/notification-preferences", nil, first)
		if r.Code != 200 || strings.Contains(r.Body.String(), "whsec_") || strings.Contains(r.Body.String(), envelope) {
			t.Fatal("unsafe preferences", r.Code)
		}
		for _, c := range decodeBody[domain.NotificationPreferences](t, r).Channels {
			if c.ID == id {
				return domain.WebhookReview{ID: id, Confirm: true, Revision: c.Revision}
			}
		}
		t.Fatal("missing channel")
		return domain.WebhookReview{}
	}
	post := func(headers map[string]string, route, k string, body any, status int, replay bool) string {
		t.Helper()
		h := maps.Clone(headers)
		if k != "" {
			h["Idempotency-Key"] = k
		}
		r := e.request(t, http.MethodPost, route, body, h)
		if r.Code != status || (r.Header().Get("Idempotency-Replayed") == "true") != replay || r.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: got %d, wanted %d (replay %t)", route, r.Code, status, replay)
		}
		if status == 200 {
			var out map[string]string
			if json.Unmarshal(r.Body.Bytes(), &out) != nil || len(out) != 1 || !strings.HasPrefix(out["secret"], "whsec_") {
				t.Fatal("unexpected key response")
			}
			return out["secret"]
		}
		if strings.Contains(r.Body.String(), "whsec_") || strings.Contains(r.Body.String(), envelope) || (status == 204 && r.Body.Len() != 0) {
			t.Fatal("unexpected disclosure")
		}
		return ""
	}
	body := review("WEBHOOK")
	foreign := maps.Clone(first)
	foreign["Origin"] = "https://other.invalid"
	missing := maps.Clone(first)
	delete(missing, "Origin")
	wrong := maps.Clone(first)
	wrong[webScopeHeader] = second[webScopeHeader]
	native := bearer(e.issueToken(t, false))
	for _, route := range []string{path, rotate} {
		k := ""
		if route == rotate {
			k = key
		}
		post(foreign, route, k, body, 403, false)
		post(missing, route, k, body, 403, false)
		post(native, route, k, body, 403, false)
		post(wrong, route, k, body, 401, false)
		post(first, route, k, review("EMAIL"), 409, false)
		post(first, route, k, review("NTFY"), 409, false)
		unconfirmed := body
		unconfirmed.Confirm = false
		post(first, route, k, unconfirmed, 400, false)
		post(first, route, k, map[string]any{"id": body.ID, "revision": body.Revision, "confirm": true, "secret": "forbidden"}, 400, false)
	}
	post(first, rotate, "", body, 400, false)
	post(first, path, key, body, 400, false)
	old := post(first, path, "", body, 200, false)
	post(first, rotate, key, body, 204, false)
	post(first, path, "", body, 409, false)
	post(second, rotate, key, body, 409, false)
	fresh := review("WEBHOOK")
	current := post(first, path, "", fresh, 200, false)
	if current == old {
		t.Fatal("key unchanged")
	}
	post(first, rotate, key, fresh, 409, false)
	post(first, rotate, key, body, 204, true)
	if post(first, path, "", fresh, 200, false) != current {
		t.Fatal("replayed rotation changed key")
	}
	var stored string
	if err := db.DB.QueryRow(`SELECT "secretEnc" FROM "NotificationChannel" WHERE id='WEBHOOK'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if got, err := secret.ReadWebhookKey(stored, testSecret); err != nil || got != current {
		t.Fatal("persisted key mismatch")
	}
	var count int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "MobileRequest" WHERE "resourceId"='rotateWebhookKey' AND operation LIKE 'rotateWebhookKey:%' AND operation NOT LIKE '%whsec_%'`).Scan(&count); err != nil || count != 1 {
		t.Fatal("rotation receipt", count, err)
	}
	db.Exec(`UPDATE "NotificationChannel" SET "secretEnc"='unreadable' WHERE id='WEBHOOK'`)
	broken := review("WEBHOOK")
	post(first, path, "", broken, 409, false)
	post(first, rotate, key+"-repair", broken, 204, false)
	if post(first, path, "", review("WEBHOOK"), 200, false) == current {
		t.Fatal("repair reused old key")
	}
	if err := db.Store.EndWebSession(t.Context(), first[webScopeHeader]); err != nil {
		t.Fatal(err)
	}
	post(first, rotate, key, body, 401, false)
	post(first, path, "", fresh, 401, false)
}
