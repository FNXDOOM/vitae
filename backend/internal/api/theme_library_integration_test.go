//go:build integration

package api

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestStandaloneThemeLibrary(t *testing.T) {
	e := standaloneAPI(t)
	const path = "/api/mobile/v1/profile/themes?profileId=profile-1"
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	if e.request(t, "GET", path, nil, nil).Code != 404 || e.request(t, "POST", path, nil, nil).Code != 404 {
		t.Fatal("themes enabled by default")
	}
	e.server.config.ThemeLibrary = true
	e.database.SeedDocuments()
	for _, h := range []map[string]string{reader, writer} {
		c := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, h)).Capabilities
		if !c["profile.themes.read"] || c["profile.themes.change"] != (h["Authorization"] == writer["Authorization"]) {
			t.Fatal("theme capability mismatch")
		}
	}
	read := func() map[string]any {
		t.Helper()
		r := e.request(t, "GET", path, nil, reader)
		if r.Code != 200 {
			t.Fatalf("themes: %d %s", r.Code, r.Body)
		}
		return decodeBody[map[string]any](t, r)
	}
	post := func(body any, want int, replay bool) {
		t.Helper()
		r := e.request(t, "POST", path, body, writer)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("theme change: %d %s, want %d replay=%t", r.Code, r.Body, want, replay)
		}
	}
	state := read()
	if len(state["themes"].([]any)) != 16 || len(state["fonts"].([]any)) != 17 {
		t.Fatal("missing catalog")
	}
	rev := state["revision"]
	writer["Idempotency-Key"] = "copy-shared-theme-001"
	copy := map[string]any{"action": "DUPLICATE", "id": "classic", "revision": rev}
	if e.request(t, "POST", path, copy, reader).Code != 403 {
		t.Fatal("reader wrote")
	}
	post(map[string]any{"action": "DELETE", "id": "classic", "confirmShared": true, "revision": rev}, 409, false)
	post(copy, 204, false)
	post(copy, 204, true)
	state = read()
	id := state["baseId"].(string)
	themes := state["themes"].([]any)
	look := themes[len(themes)-1].(map[string]any)
	if len(themes) != 17 || look["name"] != "Classic copy" || look["builtIn"] != false || id != look["id"] {
		t.Fatal("copy not selected", look)
	}
	delete(look, "id")
	delete(look, "builtIn")
	look["accent"] = "#BCD123"
	look["name"] = "  Custom  "
	look["word"] = "  Two\nwords "
	update := map[string]any{"action": "UPDATE", "id": id, "revision": state["revision"], "theme": look, "confirmShared": true}
	post(update, 409, false)
	writer["Idempotency-Key"] = "update-shared-theme-001"
	update["confirmShared"] = false
	post(update, 400, false)
	update["confirmShared"] = true
	update["id"] = "classic"
	post(update, 409, false)
	update["id"] = id
	look["accent"] = "red"
	post(update, 400, false)
	look["accent"] = "#BCD123"
	look["nameStyle"] = "INVALID"
	post(update, 400, false)
	look["nameStyle"] = "LARGE"
	post(update, 204, false)
	post(update, 204, true)
	state = read()
	after := state["themes"].([]any)[16].(map[string]any)
	if after["accent"] != "#bcd123" || after["name"] != "Custom" || after["word"] != "Two words" || after["nameStyle"] != "LARGE" {
		t.Fatal("normalized style", after)
	}
	e.database.Exec(`UPDATE "Document" SET "themeId"=? WHERE id='doc-resume'`, id)
	remove := map[string]any{"action": "DELETE", "id": id, "revision": state["revision"], "confirmShared": true}
	writer["Idempotency-Key"] = "delete-shared-theme-001"
	post(remove, 204, false)
	post(remove, 204, true)
	var linked bool
	if err := e.database.DB.QueryRow(`SELECT "themeId" IS NOT NULL FROM "Document" WHERE id='doc-resume'`).Scan(&linked); err != nil || linked || read()["baseId"] != "editorial" {
		t.Fatal("theme fallback", err)
	}
	state = read()
	writer["Idempotency-Key"] = "import-theme-file-001"
	const legacy = `{"format":"dossier-theme","version":1,"theme":{"name":"Legacy","headFont":"GEIST","bodyFont":"LORA","accent":"#112233","layout":"SINGLE","align":"LEFT","headingStyle":"RULE","density":"AIRY"}}`
	imp := map[string]any{"action": "IMPORT", "file": legacy, "revision": state["revision"]}
	for _, bad := range []string{strings.Replace(legacy, ":1,", ":5,", 1), strings.Replace(legacy, `"name"`, `"na\u006de":"One","name"`, 1), strings.Replace(legacy, "GEIST", "OTHER", 1), strings.Replace(legacy, `"name"`, `"id":"classic","name"`, 1)} {
		imp["file"] = bad
		post(imp, 400, false)
	}
	imp["file"] = legacy
	post(imp, 204, false)
	post(imp, 204, true)
	state = read()
	imported := state["themes"].([]any)[16].(map[string]any)
	if imported["photoShape"] != "CIRCLE" || imported["pageStyle"] != "WHITE" || imported["builtIn"] != false || imported["name"] != "Legacy" {
		t.Fatal(imported)
	}
	writer["Idempotency-Key"] = "create-theme-file-001"
	post(map[string]any{"action": "CREATE", "revision": state["revision"], "theme": look}, 204, false)
	if len(read()["themes"].([]any)) != 18 {
		t.Fatal("custom creation")
	}
	var raw string
	if err := e.database.DB.QueryRow(`SELECT COALESCE(CAST(settings AS TEXT),'') FROM "Profile" WHERE id='profile-2'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(raw, "baseThemeId") {
		t.Fatal("changed another profile")
	}
	var receipts int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE 'themeLibrary:%'`).Scan(&receipts); err != nil || receipts != 5 {
		t.Fatal("receipt count", receipts, err)
	}
	file, _ := json.Marshal(map[string]any{"format": "dossier-theme", "version": 4, "theme": look})
	imp["file"] = string(file)
	imp["revision"] = state["revision"]
	writer["Idempotency-Key"] = "import-theme-file-002"
	post(imp, 409, false)
	imp["revision"] = read()["revision"]
	post(imp, 204, false)
}

func TestStandaloneThemeLibrarySentCopy(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.ThemeLibrary = true
	e.database.SeedDocuments()
	headers := bearer(e.issueToken(t, false))
	const path = "/api/mobile/v1/profile/themes?profileId="
	read := func(profile string) map[string]any {
		return decodeBody[map[string]any](t, e.request(t, "GET", path+profile, nil, headers))
	}
	before := read("profile-2")
	headers["Idempotency-Key"] = "theme-before-first-send"
	copy := map[string]any{"action": "DUPLICATE", "id": "classic", "revision": read("profile-1")["revision"]}
	if r := e.request(t, "POST", path+"profile-1", copy, headers); r.Code != 204 {
		t.Fatal(r.Code)
	}
	copy["revision"] = before["revision"]
	headers["Idempotency-Key"] = "theme-other-profile-stale"
	if r := e.request(t, "POST", path+"profile-2", copy, headers); r.Code != 409 {
		t.Fatal("stale shared catalog", r.Code)
	}
	data := read("profile-1")
	id := data["baseId"].(string)
	e.database.Exec(`UPDATE "Document" SET "themeId"=? WHERE id='doc-other'`, id)
	app, err := e.database.Store.GetApplication(t.Context(), "app-other", "profile-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.database.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID: app.ID, ProfileID: "profile-2", To: domain.StatusSent, ExpectedUpdatedAt: app.UpdatedAt, Now: e.database.Now,
	}); err != nil {
		t.Fatal(err)
	}
	snapshot := func() string {
		t.Helper()
		var raw string
		if err := e.database.DB.QueryRow(`SELECT frozen FROM "Application" WHERE id='app-other'`).Scan(&raw); err != nil || !strings.Contains(raw, id) {
			t.Fatal("missing frozen theme", err)
		}
		layout, err := e.database.Store.GetDocumentLayout(t.Context(), "app-other", "profile-2", domain.DocumentKindResume)
		if err != nil || layout.Theme.ID != id || layout.Theme.Name != "Classic copy" {
			t.Fatal("changed sent layout", err)
		}
		return raw
	}
	sent := snapshot()
	headers["Idempotency-Key"] = "theme-after-first-send"
	remove := map[string]any{"action": "DELETE", "id": id, "revision": data["revision"], "confirmShared": true}
	if r := e.request(t, "POST", path+"profile-1", remove, headers); r.Code != 204 || snapshot() != sent {
		t.Fatal("delete affected sent copy", r.Code)
	}
}

func TestStandaloneThemeLibraryConcurrent(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.ThemeLibrary = true
	const path = "/api/mobile/v1/profile/themes?profileId=profile-1"
	first, second := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, false))
	for _, same := range []bool{true, false} {
		key := "other-device-library-request"
		if same {
			key = "same-device-library-request"
		}
		first["Idempotency-Key"], second["Idempotency-Key"] = key, key
		read := decodeBody[map[string]any](t, e.request(t, "GET", path, nil, first))
		body := map[string]any{"revision": read["revision"], "action": "DUPLICATE", "id": "poster"}
		start := make(chan struct{})
		results := make(chan *httptest.ResponseRecorder, 2)
		for i := range 2 {
			headers := first
			if i == 1 && !same {
				headers = second
			}
			go func() { <-start; results <- e.request(t, "POST", path, body, headers) }()
		}
		close(start)
		applied, replayed, conflicts := 0, 0, 0
		for range 2 {
			r := <-results
			switch {
			case r.Code == 204 && r.Header().Get("Idempotency-Replayed") == "true":
				replayed++
			case r.Code == 204:
				applied++
			case r.Code == 409:
				conflicts++
			default:
				t.Fatalf("copy: %d %s", r.Code, r.Body)
			}
		}
		if applied != 1 || same && replayed != 1 || !same && conflicts != 1 {
			t.Fatalf("applied=%d replayed=%d conflicts=%d", applied, replayed, conflicts)
		}
	}
	var count int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "Theme" WHERE "builtIn"=false`).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}
