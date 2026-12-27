//go:build integration

package api

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

const styleEndpoint = "/api/mobile/v1/applications/app-sent/pdf-styles?profileId=profile-1"

func TestStandaloneThemeSeed(t *testing.T) {
	api := standaloneAPI(t)
	e := api.database
	var count int
	if err := e.DB.QueryRow(`SELECT COUNT(*) FROM "Theme" WHERE "builtIn"=true`).Scan(&count); err != nil || count != 16 {
		t.Fatalf("got %d built-in themes, want 16 (%v)", count, err)
	}
	if os.Getenv("DOSSIER_TEST_NEXT_FULLSTACK") != "1" {
		return
	}
	// Compare every persisted field with the original seed, including ornaments.
	cmd := exec.Command("node", "--import", "tsx", "--input-type=module", "-e",
		`import * as lib from './src/lib/themes.ts';console.log(JSON.stringify((lib.default??lib).BUILT_IN_THEMES))`)
	cmd.Dir = filepath.Join("..", "..", "..")
	body, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var themes []map[string]any
	if err := json.Unmarshal(body, &themes); err != nil || len(themes) != count {
		t.Fatalf("seed comparison: %v", err)
	}
	rows, err := e.DB.Query(`SELECT * FROM "Theme"`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	actual := map[string]map[string]any{}
	for rows.Next() {
		values := make([]any, len(columns))
		args := make([]any, len(columns))
		for i := range values {
			args[i] = &values[i]
		}
		if err := rows.Scan(args...); err != nil {
			t.Fatal(err)
		}
		row := map[string]any{}
		for i, name := range columns {
			if name == "createdAt" || name == "updatedAt" {
				continue
			}
			value := values[i]
			switch v := value.(type) {
			case int64:
				value = v == 1
			case []byte:
				value = string(v)
			}
			row[name] = value
		}
		actual[row["id"].(string)] = row
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	api.server.config.PDFStyles = true
	h := bearer(api.issueToken(t, false))
	catalog := decodeBody[domain.PDFStyles](t, api.request(t, "GET", styleEndpoint, nil, h))
	if len(catalog.Themes) != len(themes) {
		t.Fatal("missing built-in choices")
	}
	for i, theme := range themes {
		id := theme["id"].(string)
		if catalog.Themes[i].ID != id {
			t.Fatalf("wrong picker position for %s", id)
		}
		if !reflect.DeepEqual(theme, actual[id]) {
			for key, want := range theme {
				if !reflect.DeepEqual(want, actual[id][key]) {
					t.Errorf("%s.%s: got %v, want %v", id, key, actual[id][key], want)
				}
			}
			t.Fatalf("seed mismatch for %s", id)
		}
	}
}

func addTestThemes(db *storetest.Env) {
	for _, item := range []struct{ id, name, stamp string }{
		{"newer", "Newer", "2026-01-03T00:00:00Z"}, {"older", "Older →", "2026-01-01T00:00:00Z"},
		{"invalid.id", "Private theme", "2026-01-03T00:00:00Z"}, {"blank", " \uFEFF ", "2026-01-02T00:00:00Z"},
	} {
		db.Exec(`INSERT INTO "Theme" (id,name,"headFont","bodyFont",accent,"createdAt","updatedAt")
			VALUES (?,?,'GEIST','GEIST','#123456',?,?)`, item.id, item.name, item.stamp, item.stamp)
	}
}

func TestStandalonePDFStyles(t *testing.T) {
	e := standaloneAPI(t)
	h := bearer(e.issueToken(t, true))
	addTestThemes(e.database)
	if r := e.request(t, "GET", styleEndpoint, nil, h); r.Code != 404 {
		t.Fatal("catalog enabled by default")
	}
	e.server.config.PDFStyles = true
	if r := e.request(t, "GET", styleEndpoint, nil, nil); r.Code != 401 {
		t.Fatal("missing auth")
	}
	r := e.request(t, "GET", styleEndpoint, nil, h)
	if r.Code != 200 || decodeApplicationRead("styles", r.Body.Bytes()) == nil {
		t.Fatalf("style catalog HTTP %d", r.Code)
	}
	var got domain.PDFStyles
	if err := json.Unmarshal(r.Body.Bytes(), &got); err != nil || len(got.Themes) != 18 || len(got.Fonts) != 17 ||
		got.Themes[0].ID != "editorial" || got.Themes[15].ID != "sorbet" || got.Themes[16].ID != "older" || got.Themes[17].ID != "newer" {
		t.Fatalf("unexpected catalog: %v %v", got, err)
	}
	if e.request(t, "GET", strings.Replace(styleEndpoint, "profile-1", "profile-2", 1), nil, h).Code != 404 ||
		e.request(t, "GET", styleEndpoint+"&profileId=profile-1", nil, h).Code != 400 ||
		e.request(t, "GET", strings.Replace(styleEndpoint, "pdf-styles", "documents/RESUME/pdf", 1), nil, h).Code != 404 {
		t.Fatal("incorrect scope or rendering gate")
	}
	e.database.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-sent'`)
	if e.request(t, "GET", styleEndpoint, nil, h).Code != 404 {
		t.Fatal("review application visible")
	}
	e.database.Exec(`UPDATE "Application" SET "awaitingReview"=false,"archivedAt"="updatedAt" WHERE id='app-sent'`)
	if e.request(t, "GET", styleEndpoint, nil, h).Code != 404 {
		t.Fatal("archived application visible")
	}
	e.database.Exec(`UPDATE "Application" SET "archivedAt"=NULL WHERE id='app-sent'`)
	e.database.Exec(`DELETE FROM "PersonalToken"`)
	if e.request(t, "GET", styleEndpoint, nil, h).Code != 401 {
		t.Fatal("revoked token read styles")
	}
}

func TestStandalonePDFStylesExistingInstallation(t *testing.T) {
	// The earlier Go installer applied SQL without the separate theme seed.
	e := newTestAPI(t)
	owner := regenerationIntegrationTokenID(t, e, e.issueToken(t, true))
	if err := e.database.Store.Migrate(t.Context(), e.database.Now); err != nil {
		t.Fatal(err)
	}
	empty, err := e.database.Store.PDFStyles(t.Context(), owner, "profile-1", "app-sent", e.database.Now)
	if err != nil || empty.Themes == nil || len(empty.Themes) != 0 || len(empty.Fonts) != 17 {
		t.Fatal("startup changed existing database or returned null choices", err)
	}
}

func TestPDFStylesHandoffHTTPS(t *testing.T) { runFullstackJourney(t, "styles") }

func verifyStylesHandoff(t *testing.T, h *regenerationMixedHarness, bridge, direct *httptest.Server) {
	t.Helper()
	addTestThemes(h.database)
	path := "/api/mobile/v1/applications/" + h.ready.ApplicationID + "/pdf-styles?profileId=" + h.ready.ProfileID
	var original []byte
	for _, srv := range []*httptest.Server{bridge, direct} {
		r := fullstackRequest(t, srv.Client(), srv.URL, h, "GET", path, nil, "")
		fullstackCheckHeaders(t, r)
		if r.status != 200 || !bytes.Contains(r.body, []byte(`"id":"older"`)) || original != nil && !bytes.Equal(original, r.body) {
			t.Fatalf("style catalog mismatch: HTTP %d", r.status)
		}
		original = r.body
	}
}
