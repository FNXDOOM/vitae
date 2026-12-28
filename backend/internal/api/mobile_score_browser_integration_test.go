//go:build integration

package api

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestStandaloneScoreDoesNotOfferBrowserNativeWorker(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"index.html", "flutter_bootstrap.js", "main.dart.js"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	e := standaloneWithFiles(t, dir, "")
	command := storetest.SeedMobileScoreInto(t, e.database)
	e.server.config.Standalone = true
	e.server.config.GoScoreWorker = true
	e.server.config.PositionScore = true
	e.server.config.PositionStatus = true
	e.server.config.FlutterDir = t.TempDir()
	factory, err := ai.NewUnitFactory(e.database.Store, testSecret, "0.8.0")
	if err != nil {
		t.Fatal(err)
	}
	worker, err := jobs.NewUnitWorker(e.database.Store, factory.Generate, 1, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	if err := worker.EnableMobileScoring(factory.ScoreMobilePosition); err != nil {
		t.Fatal(err)
	}
	if err := WithUnitWorker(t.Context(), worker)(e.server); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := worker.Stop(ctx); err != nil {
			t.Error(err)
		}
	})

	login := form(t, e, "/login", localOrigin, "", url.Values{"password": {fixturePassword}})
	if login.Code != http.StatusSeeOther {
		t.Fatalf("browser login = %d", login.Code)
	}
	var sessionCookie *http.Cookie
	for _, cookie := range login.Result().Cookies() {
		if cookie.Name == auth.SessionCookieName() {
			sessionCookie = cookie
		}
	}
	if sessionCookie == nil {
		t.Fatal("browser session was not established")
	}
	headers := map[string]string{"Origin": localOrigin, "Cookie": sessionCookie.Name + "=" + sessionCookie.Value}
	session := e.request(t, http.MethodGet, "/api/browser/v1/session", nil, headers)
	if session.Code != 200 {
		t.Fatalf("browser session = %d", session.Code)
	}
	headers[webScopeHeader] = decodeBody[map[string]string](t, session)["id"]
	capabilities := decodeBody[sessionResponse](t, e.request(t, http.MethodGet, "/api/mobile/v1/session", nil, headers)).Capabilities
	if capabilities["positions.score"] {
		t.Fatal("browser received a native scoring capability")
	}
	review := e.request(t, http.MethodPost, "/api/mobile/v1/positions/"+command.PositionID+"/score?profileId="+command.ProfileID, map[string]string{"revision": command.Revision}, headers)
	if review.Code != http.StatusNotFound {
		t.Fatalf("browser score start = %d", review.Code)
	}
	var count int
	if err := e.database.DB.QueryRow(`SELECT count(*) FROM "Job" WHERE type='mobile-position-score'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("browser created native score work")
	}
}
