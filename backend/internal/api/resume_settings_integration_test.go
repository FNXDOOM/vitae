//go:build integration

package api

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStandaloneResumeSettings(t *testing.T) {
	e := standaloneAPI(t)
	const path = "/api/mobile/v1/profile/resume-settings?profileId=profile-1"
	const other = "/api/mobile/v1/profile/resume-settings?profileId=profile-2"
	writer, reader := bearer(e.issueToken(t, false)), bearer(e.issueToken(t, true))
	writer["Idempotency-Key"] = "resume-preferences-one"
	if e.request(t, "POST", path, nil, nil).Code != 404 || e.request(t, "GET", path, nil, nil).Code != 404 {
		t.Fatal("settings on by default")
	}
	e.server.config.ResumeSettings = true
	e.database.Exec(`UPDATE "Profile" SET settings='{"skillOrder":"manual","projectsOnResume":"0","resumeLanguage":"Dutch","baseThemeId":"missing","extra":"keep"}' WHERE id='profile-1'`)
	read := func() map[string]any {
		t.Helper()
		r := e.request(t, "GET", path, nil, reader)
		if r.Code != 200 {
			t.Fatalf("read: %d %s", r.Code, r.Body)
		}
		return decodeBody[map[string]any](t, r)
	}
	state := read()
	if state["themeId"] != "editorial" || state["projects"] != float64(0) || state["items"] != float64(5) || state["language"] != "Dutch" || len(state["languages"].([]any)) != 21 {
		t.Fatalf("unexpected settings: %v", state)
	}
	for _, h := range []map[string]string{reader, writer} {
		c := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, h)).Capabilities
		if !c["profile.resume.read"] || c["profile.resume.change"] != (h["Idempotency-Key"] != "") {
			t.Fatal("settings capability mismatch")
		}
	}
	post := func(url string, body any, h map[string]string, want int, replay bool) {
		t.Helper()
		r := e.request(t, "POST", url, body, h)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("write: %d %s, want %d replay=%t", r.Code, r.Body, want, replay)
		}
	}
	body := map[string]any{"revision": state["revision"], "themeId": "classic", "fit": true, "language": "Arabic", "projects": 2, "items": 0}
	post(path, body, reader, 403, false)
	post(path, `{"revision":"`+state["revision"].(string)+`","fit":false,"fit":true}`, writer, 400, false)
	for _, bad := range []map[string]any{{"items": 21}, {"projects": -1}, {"language": "Arabic "}, {"fit": nil}, {"unknown": true}, {"items": 1.5}, {}} {
		bad["revision"] = state["revision"]
		post(path, bad, writer, 400, false)
	}
	post(path, map[string]any{"themeId": "gone", "revision": state["revision"]}, writer, 409, false)
	post(path, body, writer, 204, false)
	post(path, body, writer, 204, true)
	post(other, body, writer, 409, false)
	body["items"] = 5
	post(path, body, writer, 409, false)
	writer["Idempotency-Key"] = "resume-preferences-two"
	post(path, body, writer, 409, false)
	fresh := read()
	if fresh["themeId"] != "classic" || fresh["language"] != "Arabic" || fresh["projects"] != float64(2) || fresh["items"] != float64(0) || fresh["fit"] != true {
		t.Fatalf("roundtrip: %v", fresh)
	}
	post(path, map[string]any{"revision": fresh["revision"], "language": ""}, writer, 204, false)
	var raw string
	if err := e.database.DB.QueryRow(`SELECT settings FROM "Profile" WHERE id='profile-1'`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var values map[string]string
	if json.Unmarshal([]byte(raw), &values) != nil || values["extra"] != "keep" || values["skillOrder"] != "manual" || values["projectsOnResume"] != "2" || values["sectionItemsOnResume"] != "0" || values["fitBaseResume"] != "true" || strings.Contains(raw, "resumeLanguage") {
		t.Fatalf("legacy settings: %s", raw)
	}
}
