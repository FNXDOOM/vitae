package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/config"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestGmailReply(t *testing.T) {
	server, err := New(&regenerationDisabledStore{}, regenerationAuthenticator(t),
		config.Config{Version: "test", NextInternalURL: "https://next.example.com", GmailRead: true, GmailDrafts: true},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if server.capabilities(domain.Identity{})["gmail.reply"] {
		t.Fatal("draft access granted sending")
	}
	server.config.GmailReply = true
	if server.capabilities(domain.Identity{ReadOnly: true})["gmail.reply"] || !server.capabilities(domain.Identity{})["gmail.reply"] {
		t.Fatal("unexpected send permissions")
	}
	digest := strings.Repeat("a", 64)
	proof := "1900000000000." + digest
	body := `{"emailId":"msg","revision":"` + digest + `"`
	confirm := body + `,"confirmation":"` + proof + `"}`
	review := `{"account":"a@example.test","to":"b@example.test","subject":"Re: Hi","body":"Yes","confirmation":"` + proof + `","receipt":"` + digest + `"}`
	for _, tc := range []struct {
		method, input, response string
		want                    int
	}{
		{"POST", body + "}", review, 200},
		{"POST", body + "}", `{"status":"SENT"}`, 502},
		{"POST", confirm, `{"status":"SENT"}`, 200},
		{"POST", confirm, `{"status":"UNKNOWN"}`, 502},
		{"POST", confirm, review, 502},
		{"POST", body + `,"confirmation":null}`, "", 400},
		{"POST", body + `,"to":"other@example.test"}`, "", 400},
		{"GET", "", `{"status":"UNKNOWN"}`, 200},
		{"GET", "", `{"status":"SENT","body":"private"}`, 502},
	} {
		calls := 0
		server.internalClient = &http.Client{Transport: regenerationRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			var payload map[string]string
			if req.URL.Path != auth.MobileReplyPath || req.Header.Get("X-Dossier-Internal-Signature") == "" ||
				json.NewDecoder(req.Body).Decode(&payload) != nil || payload["applicationId"] != "app" || payload["profileId"] != "p1" {
				t.Fatal("invalid signed message")
			}
			if tc.method == "GET" {
				if payload["operation"] != "status" || payload["receipt"] != digest || len(payload) != 4 {
					t.Fatal("invalid receipt request")
				}
			} else if payload["operation"] != "reply" || (payload["confirmation"] == proof) != (tc.input == confirm) {
				t.Fatal("invalid reply operation")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.response))}, nil
		})}
		req := httptest.NewRequest(tc.method, "/api/mobile/v1/applications/app/gmail/reply?profileId=p1", strings.NewReader(tc.input))
		req.SetPathValue("id", "app")
		req.SetPathValue("receipt", digest)
		req.Header.Set("Authorization", "Bearer device")
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		server.gmailReply(out, req)
		if out.Code != tc.want || calls > 1 || (calls == 0) != (tc.want == 400) {
			t.Fatalf("got %d want %d, calls %d: %s", out.Code, tc.want, calls, out.Body.String())
		}
	}
}
