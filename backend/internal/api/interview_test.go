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

func TestInterviewReviewAndConfirmation(t *testing.T) {
	server, err := New(&regenerationDisabledStore{}, regenerationAuthenticator(t),
		config.Config{Version: "test", NextInternalURL: "https://next.example.com", CalendarRead: true, CalendarCreate: true},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	if server.capabilities(domain.Identity{ReadOnly: true})["calendar.create"] || !server.capabilities(domain.Identity{})["calendar.create"] {
		t.Fatal("unexpected scheduling permissions")
	}
	if server.capabilities(domain.Identity{})["calendar.change"] {
		t.Fatal("creation must not grant permission to edit existing interviews")
	}
	server.config.CalendarChange = true
	if server.capabilities(domain.Identity{ReadOnly: true})["calendar.change"] || !server.capabilities(domain.Identity{})["calendar.change"] {
		t.Fatal("unexpected interview change permissions")
	}
	proof := "1900000000000." + strings.Repeat("a", 64)
	body := `{"revision":"2026-12-01T12:00:00Z","start":"2031-04-23T11:00:00.000Z"`
	confirmation := `,"confirmation":"` + proof + `"}`
	move := body + `,"operation":"move","previous":"2031-04-22T11:00:00.000Z"`
	remove := body + `,"operation":"delete","previous":"2031-04-23T11:00:00.000Z"`
	review := `{"account":"jane@example.test","calendar":"primary","summary":"Interview","minutes":45,"confirmation":"` + proof + `"}`
	for _, tc := range []struct {
		request, response string
		status            int
	}{
		{body + "}", review, 200},
		{body + confirmation, `{"applied":true}`, 200},
		{body + confirmation, review, 502},
		{body + "}", `{"applied":true}`, 502},
		{body + `,"confirmation":null}`, "", 400},
		{move + "}", review, 200},
		{move + confirmation, `{"applied":true}`, 200},
		{remove + confirmation, `{"applied":true}`, 200},
		{strings.Replace(move, "move", "delete", 1) + confirmation, "", 400},
		{strings.Replace(remove, "delete", "move", 1) + confirmation, "", 400},
	} {
		calls := 0
		server.internalClient = &http.Client{Transport: regenerationRoundTripFunc(func(req *http.Request) (*http.Response, error) {
			calls++
			var data map[string]string
			if req.URL.Path != auth.MobileInterviewPath || req.Header.Get("X-Dossier-Internal-Signature") == "" ||
				json.NewDecoder(req.Body).Decode(&data) != nil || data["profileId"] != "p1" || data["applicationId"] != "app" ||
				(data["confirmation"] == proof) != strings.Contains(tc.request, proof) {
				t.Fatal("incorrect signed interview request")
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.response))}, nil
		})}
		req := httptest.NewRequest("POST", "/api/mobile/v1/applications/app/calendar/schedule?profileId=p1", strings.NewReader(tc.request))
		req.SetPathValue("id", "app")
		req.Header.Set("Authorization", "Bearer device")
		req.Header.Set("Content-Type", "application/json")
		out := httptest.NewRecorder()
		if strings.Contains(tc.request, `"operation"`) {
			server.changeInterview(out, req)
		} else {
			server.scheduleInterview(out, req)
		}
		if out.Code != tc.status || calls > 1 || (tc.status == 400 && calls != 0) {
			t.Fatalf("got %d, expected %d, calls %d: %s", out.Code, tc.status, calls, out.Body.String())
		}
	}
}
