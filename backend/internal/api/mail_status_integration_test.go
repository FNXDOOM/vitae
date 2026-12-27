//go:build integration

package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
)

func TestStandaloneMailStatus(t *testing.T) {
	e := standaloneAPI(t)
	var logs bytes.Buffer
	e.server.logger = slog.New(slog.NewTextHandler(&logs, nil))
	raw := e.issueToken(t, false)
	writer, other, reader := bearer(raw), bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	cfg := &e.server.config
	cfg.GmailRead = true
	handle := strings.Repeat("a", 64)
	base := "/api/mobile/v1/applications/app-sent/gmail/"
	scope := "?profileId=profile-1"
	path := base + "reply/" + handle + scope
	check := func(target string, headers map[string]string, want int, status string) {
		t.Helper()
		r := e.request(t, "GET", target, nil, headers)
		if r.Code != want || status != "" && strings.TrimSpace(r.Body.String()) != `{"status":"`+status+`"}` {
			t.Fatalf("receipt result: HTTP %d, expected %d %s", r.Code, want, status)
		}
	}
	check(path, writer, 404, "")
	cfg.GmailStatus = true
	check(path, nil, 401, "")
	check(path, reader, 403, "")
	check(strings.Replace(path, "profile-1", "profile-2", 1), writer, 404, "")
	check(strings.Replace(path, handle, "bad", 1), writer, 400, "")
	check(path, writer, 200, "UNKNOWN")
	identity, err := e.database.Store.VerifyPersonalToken(t.Context(), auth.HashToken(raw), e.auth.Fingerprint(), e.database.Now)
	if err != nil {
		t.Fatal(err)
	}
	id := identity.ID
	key := auth.HashToken(`[{"applicationId":"app-sent","profileId":"profile-1","tokenId":"` + id + `"},"` + handle + `"]`)
	e.database.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash","mobileReceipt") VALUES ('test','body',?)`, key)
	check(path, writer, 200, "UNKNOWN")
	e.database.Exec(`UPDATE "GmailReplyDelivery" SET "sentId"='private-provider-id' WHERE "incomingHash"='test'`)
	check(path, writer, 200, "SENT")
	check(path, other, 200, "UNKNOWN")
	check(base+"delivery/"+handle+scope, writer, 200, "UNKNOWN")
	for _, h := range []map[string]string{writer, reader} {
		c := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, h)).Capabilities
		if c["gmail.status"] != (h["Authorization"] == writer["Authorization"]) || c["gmail.reply"] || c["gmail.delivery"] || c["gmail.drafts"] {
			t.Fatal("unexpected status permissions")
		}
	}
	for _, kind := range []string{"delivery", "reply"} {
		if e.request(t, "POST", base+kind+scope, map[string]string{}, writer).Code != 404 {
			t.Fatal("status enabled sending")
		}
	}
	e.database.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-sent'`)
	check(path, writer, 404, "")
	e.database.Exec(`DELETE FROM "PersonalToken" WHERE id=?`, id)
	check(path, writer, 401, "")
	if strings.Contains(logs.String(), handle) || !strings.Contains(logs.String(), "/gmail/reply/{receipt}") ||
		!strings.Contains(logs.String(), "/gmail/delivery/{receipt}") {
		t.Fatal("receipt paths were not redacted in request logs")
	}
}

func verifyStatusHandoff(t *testing.T, h *regenerationMixedHarness, bridge, direct *httptest.Server) {
	t.Helper()
	handle := strings.Repeat("b", 64)
	for _, kind := range []string{"reply", "delivery"} {
		path := "/api/mobile/v1/applications/" + h.ready.ApplicationID + "/gmail/" + kind + "/" + handle + "?profileId=" + h.ready.ProfileID
		scope := `{"applicationId":"` + h.ready.ApplicationID + `","profileId":"` + h.ready.ProfileID + `","tokenId":"` + h.ready.TokenID + `"}`
		if kind == "delivery" {
			scope = `"delivery",` + scope
		}
		key := auth.HashToken(`[` + scope + `,"` + handle + `"]`)
		h.database.Exec(`INSERT INTO "GmailReplyDelivery" ("incomingHash","bodyHash","mobileReceipt") VALUES (?,'fixture',?)`, kind, key)
		for _, want := range []string{"UNKNOWN", "SENT"} {
			if want == "SENT" {
				h.database.Exec(`UPDATE "GmailReplyDelivery" SET "sentId"='accepted' WHERE "mobileReceipt"=?`, key)
			}
			for _, server := range []*httptest.Server{bridge, direct} {
				res := fullstackRequest(t, server.Client(), server.URL, h, "GET", path, nil, "")
				var body map[string]string
				if res.status != 200 || json.Unmarshal(res.body, &body) != nil || len(body) != 1 || body["status"] != want {
					t.Fatalf("%s status mismatch: HTTP %d want %s", kind, res.status, want)
				}
			}
		}
	}
}
