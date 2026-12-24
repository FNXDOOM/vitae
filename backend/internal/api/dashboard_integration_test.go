//go:build integration

package api

import (
	"net/http"
	"strings"
	"testing"
)

func TestDashboardProfileJourney(t *testing.T) {
	env := newTestAPI(t)
	headers := bearer(env.pairDevice(t))
	const path = "/api/mobile/v1/dashboard"
	for _, query := range []string{"", "?profileId=profile-1&profileId=profile-2"} {
		if res := env.request(t, http.MethodGet, path+query, nil, headers); res.Code != 400 {
			t.Fatalf("invalid scope: %d", res.Code)
		}
	}
	const scoped = path + "?profileId=profile-1"
	if env.request(t, http.MethodGet, scoped, nil, nil).Code != 401 {
		t.Fatal("dashboard must require a device")
	}
	env.database.Exec(`UPDATE "Application" SET "status"='OFFER', "furthestStage"='OFFER' WHERE "id"='app-sent'`)
	env.database.Exec(`INSERT INTO "Offer" ("id","applicationId","decideBy","updatedAt") VALUES ('offer-1','app-sent',?,?)`,
		"2026-12-25", "2026-12-01T00:00:00.000Z")
	res := env.request(t, http.MethodGet, scoped, nil, headers)
	body := res.Body.String()
	if res.Code != 200 || !strings.Contains(body, `"day":"2026-12-25"`) || !strings.Contains(body, `"action":"REVIEW"`) ||
		!strings.Contains(body, `"offers":1`) || strings.Contains(body, "app-other") {
		t.Fatalf("dashboard: %d %s", res.Code, body)
	}
	env.database.Exec(`UPDATE "Application" SET "archivedAt"=? WHERE "id"='app-sent'`, "2026-12-01T00:00:00.000Z")
	body = env.request(t, http.MethodGet, scoped, nil, headers).Body.String()
	if !strings.Contains(body, `"priorities":[]`) || !strings.Contains(body, `"offers":1`) {
		t.Fatal(body)
	}
}
