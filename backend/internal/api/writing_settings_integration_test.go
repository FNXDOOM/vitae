//go:build integration

package api

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func browserSettingsFixture(t *testing.T) (*testAPI, map[string]string, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range []string{"index.html", "flutter_bootstrap.js", "main.dart.js"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	e := standaloneWithFiles(t, dir, "")

	login := func() map[string]string {
		t.Helper()
		r := form(t, e, "/login", localOrigin, "", url.Values{"password": {fixturePassword}})
		if r.Code != http.StatusSeeOther {
			t.Fatalf("browser login: %d %s", r.Code, r.Body)
		}
		h := map[string]string{"Origin": localOrigin}
		for _, cookie := range r.Result().Cookies() {
			if cookie.Name == auth.SessionCookieName() {
				h["Cookie"] = cookie.Name + "=" + cookie.Value
			}
		}
		if h["Cookie"] == "" {
			t.Fatal("browser login did not set a session cookie")
		}
		scope := e.request(t, http.MethodGet, "/api/browser/v1/session", nil, h)
		if scope.Code != http.StatusOK {
			t.Fatalf("browser bootstrap: %d %s", scope.Code, scope.Body)
		}
		h[webScopeHeader] = decodeBody[map[string]string](t, scope)["id"]
		return h
	}
	return e, login(), login()
}

func TestWritingSettings(t *testing.T) {
	const path = "/api/browser/v1/writing-settings"
	e, first, second := browserSettingsFixture(t)
	web := domain.Identity{Web: true}
	if e.server.capabilities(web)["settings.writing"] {
		t.Fatal("disabled editor advertised")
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

	stamp := e.database.Now.Add(-time.Hour)
	insert := func(key, value string) {
		e.database.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES (?,?,?)`, key, value, stamp)
	}
	unrelated := map[string]string{
		"provider":         "LOCAL",
		"baseUrl":          "http://127.0.0.1:11434",
		"model":            "fixture-writing-model",
		"apiKeyEnc":        "keep-encrypted-credential",
		"scoringProvider":  "OPENAI",
		"scoringModel":     "fixture-scoring-model",
		"guidance":         `{"house-style":{"text":"Keep it short.","from":1}}`,
		"showDiff":         "false",
		"fileNamePattern":  "{name} - {company} - {doc}",
		"unrelatedSetting": "keep-me",
	}
	for key, value := range unrelated {
		insert(key, value)
	}
	const aiTestValue = `{"at":"2026-12-19T11:00:00.000Z","provider":"LOCAL","baseUrl":"http://127.0.0.1:11434","model":"fixture-writing-model","ok":true,"seconds":0.2,"error":null}`
	insert("aiTest", aiTestValue)

	stored := func(key string) (string, bool) {
		t.Helper()
		var value string
		err := e.database.DB.QueryRow(testSQLParam(`SELECT value FROM "Setting" WHERE "key"=?`), key).Scan(&value)
		if err == sql.ErrNoRows {
			return "", false
		}
		if err != nil {
			t.Fatalf("read setting %s: %v", key, err)
		}
		return value, true
	}
	readCustom := func() []string {
		t.Helper()
		raw, ok := stored("customLanguages")
		if !ok {
			return nil
		}
		var list []string
		if err := json.Unmarshal([]byte(raw), &list); err != nil {
			t.Fatalf("customLanguages = %q: %v", raw, err)
		}
		return list
	}
	checkPreserved := func() {
		t.Helper()
		for key, want := range unrelated {
			if got, ok := stored(key); !ok || got != want {
				t.Fatalf("unrelated setting %s = %q, present=%t; want %q", key, got, ok, want)
			}
		}
	}

	e.server.config.WritingSettings = true
	if !e.server.capabilities(web)["settings.writing"] || e.server.capabilities(domain.Identity{})["settings.writing"] {
		t.Fatal("unexpected writing capability")
	}

	type view struct {
		Revision  string            `json:"revision"`
		Languages []string          `json:"languages"`
		Values    map[string]string `json:"values"`
	}
	baseLanguages := []string{
		"English", "Dutch", "German", "French", "Spanish", "Italian", "Portuguese", "Polish", "Swedish",
		"Danish", "Norwegian", "Finnish", "Czech", "Greek", "Turkish", "Arabic", "Persian", "Hindi",
		"Chinese (Simplified)", "Japanese", "Korean",
	}
	defaults := map[string]string{
		"aiTimeoutSeconds": "",
		"aiThinking":       "auto",
		"creativity":       "BALANCED",
		"strict":           "true",
		"docLanguage":      "",
		"paper":            "A4",
		"dateFormat":       "DAY_MONTH_YEAR",
		"includeRefs":      "false",
		"entrySkills":      "true",
	}
	expectValues := func(got, want map[string]string) {
		t.Helper()
		if !maps.Equal(got, want) {
			t.Fatalf("writing values = %v, want %v", got, want)
		}
	}
	expectLanguages := func(v view, extra ...string) {
		t.Helper()
		want := append(slices.Clone(baseLanguages), extra...)
		if !slices.Equal(v.Languages, want) {
			t.Fatalf("writing languages = %v, want %v", v.Languages, want)
		}
	}
	read := func(headers map[string]string) view {
		t.Helper()
		r := e.request(t, http.MethodGet, path, nil, headers)
		if r.Code != http.StatusOK {
			t.Fatalf("GET writing settings: %d %s", r.Code, r.Body)
		}
		if strings.Contains(r.Body.String(), unrelated["apiKeyEnc"]) || strings.Contains(r.Body.String(), unrelated["model"]) {
			t.Fatal("provider settings exposed")
		}
		v := decodeBody[view](t, r)
		if len(v.Revision) != 64 {
			t.Fatalf("revision = %q, want 64 hex characters", v.Revision)
		}
		if _, err := hex.DecodeString(v.Revision); err != nil {
			t.Fatalf("revision = %q: %v", v.Revision, err)
		}
		if v.Languages == nil || v.Values == nil {
			t.Fatalf("writing settings have null collections: %s", r.Body)
		}
		return v
	}
	changeBody := func(revision string, changes any) map[string]any {
		return map[string]any{"revision": revision, "confirm": true, "changes": changes}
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
			t.Fatalf("POST writing settings: status=%d replay=%q body=%s; want status=%d replay=%t", r.Code, r.Header().Get("Idempotency-Replayed"), r.Body, want, replay)
		}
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

	initial := read(first)
	noOrigin := maps.Clone(first)
	delete(noOrigin, "Origin")
	post(noOrigin, "settings-no-origin", changeBody(initial.Revision, map[string]string{"paper": "LETTER"}), 403, false)
	expectValues(initial.Values, defaults)
	expectLanguages(initial)
	if other := read(second); other.Revision != initial.Revision || !maps.Equal(other.Values, defaults) {
		t.Fatalf("another browser read a different writing state: %+v", other)
	}
	checkPreserved()
	if got, ok := stored("aiTest"); !ok || got != aiTestValue {
		t.Fatalf("seeded aiTest = %q, present=%t", got, ok)
	}

	invalidSeq := 0
	reject := func(name string, body any) {
		t.Helper()
		invalidSeq++
		headers := maps.Clone(first)
		headers["Idempotency-Key"] = fmt.Sprintf("writing-settings-invalid-%03d", invalidSeq)
		r := e.request(t, http.MethodPost, path, body, headers)
		if r.Code != http.StatusBadRequest || r.Header().Get("Idempotency-Replayed") != "" {
			t.Fatalf("%s: status=%d replay=%q body=%s", name, r.Code, r.Header().Get("Idempotency-Replayed"), r.Body)
		}
	}

	validForInvalidKey := changeBody(initial.Revision, map[string]string{"strict": "false"})
	post(first, "", validForInvalidKey, http.StatusBadRequest, false)
	post(first, "short-key", validForInvalidKey, http.StatusBadRequest, false)
	post(first, "writing settings key with spaces", validForInvalidKey, http.StatusBadRequest, false)
	post(first, "writing-settings-stale-zero-001", changeBody(strings.Repeat("0", 64), map[string]string{"strict": "false"}), http.StatusConflict, false)

	reject("missing revision", map[string]any{"confirm": true, "changes": map[string]string{"strict": "false"}})
	reject("malformed revision", map[string]any{"revision": "not-a-revision", "confirm": true, "changes": map[string]string{"strict": "false"}})
	reject("non-hex revision", map[string]any{"revision": strings.Repeat("z", 64), "confirm": true, "changes": map[string]string{"strict": "false"}})
	reject("missing confirm", map[string]any{"revision": initial.Revision, "changes": map[string]string{"strict": "false"}})
	reject("duplicate confirmation", json.RawMessage(`{"revision":"`+initial.Revision+`","changes":{"strict":"false"},"confirm":false,"confirm":true}`))
	reject("ambiguous setting", json.RawMessage(`{"revision":"`+initial.Revision+`","changes":{"strict":"true","strict":"false"},"confirm":true}`))
	reject("unpaired surrogate", json.RawMessage(`{"revision":"`+initial.Revision+`","changes":{"docLanguage":"\ud800"},"confirm":true}`))
	reject("confirm false", map[string]any{"revision": initial.Revision, "confirm": false, "changes": map[string]string{"strict": "false"}})
	reject("confirm wrong type", map[string]any{"revision": initial.Revision, "confirm": "true", "changes": map[string]string{"strict": "false"}})
	reject("unknown top-level field", map[string]any{"revision": initial.Revision, "confirm": true, "changes": map[string]string{"strict": "false"}, "extra": true})
	reject("missing changes", map[string]any{"revision": initial.Revision, "confirm": true})
	reject("null changes", map[string]any{"revision": initial.Revision, "confirm": true, "changes": nil})
	reject("empty changes", changeBody(initial.Revision, map[string]string{}))
	for _, tc := range []struct {
		name    string
		changes map[string]any
	}{
		{name: "unknown key", changes: map[string]any{"unknown": "true"}},
		{name: "aiTest is not editable", changes: map[string]any{"aiTest": "null"}},
		{name: "non-string boolean", changes: map[string]any{"strict": false}},
		{name: "non-string number", changes: map[string]any{"aiTimeoutSeconds": 300}},
		{name: "null value", changes: map[string]any{"docLanguage": nil}},
		{name: "timeout below minimum", changes: map[string]any{"aiTimeoutSeconds": "4"}},
		{name: "timeout above maximum", changes: map[string]any{"aiTimeoutSeconds": "3601"}},
		{name: "timeout not an integer", changes: map[string]any{"aiTimeoutSeconds": "5.0"}},
		{name: "timeout leading space", changes: map[string]any{"aiTimeoutSeconds": " 300"}},
		{name: "thinking invalid", changes: map[string]any{"aiThinking": "on"}},
		{name: "thinking wrong case", changes: map[string]any{"aiThinking": "AUTO"}},
		{name: "creativity wrong case", changes: map[string]any{"creativity": "balanced"}},
		{name: "creativity invalid", changes: map[string]any{"creativity": "CREATIVE"}},
		{name: "strict not a boolean string", changes: map[string]any{"strict": "yes"}},
		{name: "strict wrong case", changes: map[string]any{"strict": "TRUE"}},
		{name: "paper wrong case", changes: map[string]any{"paper": "Letter"}},
		{name: "paper invalid", changes: map[string]any{"paper": "Legal"}},
		{name: "date format invalid", changes: map[string]any{"dateFormat": "DMY"}},
		{name: "includeRefs not a boolean string", changes: map[string]any{"includeRefs": "1"}},
		{name: "entrySkills not a boolean string", changes: map[string]any{"entrySkills": "0"}},
		{name: "language whitespace only", changes: map[string]any{"docLanguage": " \t "}},
		{name: "language over 60 UTF-16 units", changes: map[string]any{"docLanguage": strings.Repeat("é", 61)}},
		{name: "language astral over 60 UTF-16 units", changes: map[string]any{"docLanguage": strings.Repeat("𐐷", 31)}},
		{name: "language control character", changes: map[string]any{"docLanguage": "French\n"}},
		{name: "mixed valid and invalid", changes: map[string]any{"paper": "LETTER", "aiThinking": "maybe", "strict": "false"}},
	} {
		reject(tc.name, changeBody(initial.Revision, tc.changes))
	}

	unchanged := read(first)
	if unchanged.Revision != initial.Revision {
		t.Fatalf("rejected writes changed revision: %q -> %q", initial.Revision, unchanged.Revision)
	}
	expectValues(unchanged.Values, defaults)
	expectLanguages(unchanged)
	if _, ok := stored("customLanguages"); ok {
		t.Fatal("rejected language wrote customLanguages")
	}
	checkPreserved()
	if got, ok := stored("aiTest"); !ok || got != aiTestValue {
		t.Fatalf("rejected writes changed aiTest: %q, present=%t", got, ok)
	}

	partialBody := changeBody(initial.Revision, map[string]string{"creativity": "EXPRESSIVE", "strict": "false"})
	post(first, "writing-settings-partial-001", partialBody, http.StatusNoContent, false)
	partial := read(first)
	partialValues := maps.Clone(defaults)
	partialValues["creativity"] = "EXPRESSIVE"
	partialValues["strict"] = "false"
	expectValues(partial.Values, partialValues)
	expectLanguages(partial)
	if got, ok := stored("aiTest"); !ok || got != aiTestValue {
		t.Fatalf("unrelated edit changed aiTest: %q, present=%t", got, ok)
	}
	checkPreserved()

	post(first, "writing-settings-partial-001", partialBody, http.StatusNoContent, true)
	post(second, "writing-settings-partial-001", partialBody, http.StatusConflict, false)
	post(first, "writing-settings-partial-001", changeBody(partial.Revision, map[string]string{"strict": "true"}), http.StatusConflict, false)
	post(first, "writing-settings-stale-002", changeBody(initial.Revision, map[string]string{"paper": "LETTER"}), http.StatusConflict, false)
	afterRejected := read(first)
	if afterRejected.Revision != partial.Revision {
		t.Fatalf("rejected receipt changed revision: %q -> %q", partial.Revision, afterRejected.Revision)
	}
	expectValues(afterRejected.Values, partialValues)
	expectLanguages(afterRejected)

	mixedChanges := map[string]string{
		"aiTimeoutSeconds": "300",
		"aiThinking":       "off",
		"docLanguage":      "  french  ",
		"paper":            "LETTER",
		"dateFormat":       "NUMERIC",
		"includeRefs":      "true",
		"entrySkills":      "false",
	}
	post(first, "writing-settings-mixed-001", changeBody(partial.Revision, mixedChanges), http.StatusNoContent, false)
	mixed := read(first)
	mixedValues := maps.Clone(partialValues)
	mixedValues["aiTimeoutSeconds"] = "300"
	mixedValues["aiThinking"] = "off"
	mixedValues["docLanguage"] = "French"
	mixedValues["paper"] = "LETTER"
	mixedValues["dateFormat"] = "NUMERIC"
	mixedValues["includeRefs"] = "true"
	mixedValues["entrySkills"] = "false"
	expectValues(mixed.Values, mixedValues)
	expectLanguages(mixed)
	if _, ok := stored("customLanguages"); ok {
		t.Fatal("lower-case built-in language was stored as custom")
	}
	if _, ok := stored("aiTest"); ok {
		t.Fatal("changing thinking kept aiTest")
	}
	checkPreserved()

	post(first, "writing-settings-timeout-min-001", changeBody(mixed.Revision, map[string]string{"aiTimeoutSeconds": "5"}), http.StatusNoContent, false)
	minTimeout := read(first)
	minValues := maps.Clone(mixedValues)
	minValues["aiTimeoutSeconds"] = "5"
	expectValues(minTimeout.Values, minValues)
	expectLanguages(minTimeout)
	post(first, "writing-settings-timeout-max-001", changeBody(minTimeout.Revision, map[string]string{"aiTimeoutSeconds": "3600"}), http.StatusNoContent, false)
	maxTimeout := read(first)
	maxValues := maps.Clone(minValues)
	maxValues["aiTimeoutSeconds"] = "3600"
	expectValues(maxTimeout.Values, maxValues)
	expectLanguages(maxTimeout)

	post(first, "writing-settings-custom-add-001", changeBody(maxTimeout.Revision, map[string]string{"docLanguage": "  Klingon  "}), http.StatusNoContent, false)
	klingon := read(first)
	klingonValues := maps.Clone(maxValues)
	klingonValues["docLanguage"] = "Klingon"
	expectValues(klingon.Values, klingonValues)
	expectLanguages(klingon, "Klingon")
	if got := readCustom(); !slices.Equal(got, []string{"Klingon"}) {
		t.Fatalf("custom languages after adding Klingon = %v", got)
	}
	post(first, "writing-settings-custom-case-001", changeBody(klingon.Revision, map[string]string{"docLanguage": "klingon"}), http.StatusNoContent, false)
	canonical := read(first)
	expectValues(canonical.Values, klingonValues)
	expectLanguages(canonical, "Klingon")
	if got := readCustom(); !slices.Equal(got, []string{"Klingon"}) {
		t.Fatalf("custom languages changed on canonical case replay: %v", got)
	}

	// U+10437 is one rune, four UTF-8 bytes and two UTF-16 code units; 30 of
	// them are exactly 60 UTF-16 code units.
	boundaryLanguage := strings.Repeat("𐐷", 30)
	post(first, "writing-settings-custom-utf16-001", changeBody(canonical.Revision, map[string]string{"docLanguage": boundaryLanguage}), http.StatusNoContent, false)
	limited := read(first)
	limitedValues := maps.Clone(klingonValues)
	limitedValues["docLanguage"] = boundaryLanguage
	expectValues(limited.Values, limitedValues)
	expectLanguages(limited, "Klingon", boundaryLanguage)
	if got := readCustom(); !slices.Equal(got, []string{"Klingon", boundaryLanguage}) {
		t.Fatalf("custom languages after 60 UTF-16 boundary = %v", got)
	}

	post(first, "writing-settings-reset-001", changeBody(limited.Revision, map[string]string{"aiTimeoutSeconds": "", "docLanguage": ""}), http.StatusNoContent, false)
	reset := read(first)
	resetValues := maps.Clone(limitedValues)
	resetValues["aiTimeoutSeconds"] = ""
	resetValues["docLanguage"] = ""
	expectValues(reset.Values, resetValues)
	expectLanguages(reset, "Klingon", boundaryLanguage)
	if got := readCustom(); !slices.Equal(got, []string{"Klingon", boundaryLanguage}) {
		t.Fatalf("resetting the language dropped custom languages: %v", got)
	}
	if _, ok := stored("aiTimeoutSeconds"); ok {
		t.Fatal("resetting timeout stored an empty aiTimeoutSeconds row")
	}
	if _, ok := stored("docLanguage"); ok {
		t.Fatal("resetting language stored an empty docLanguage row")
	}
	checkPreserved()

	insert("aiTest", aiTestValue)
	post(first, "writing-settings-thinking-auto-001", changeBody(reset.Revision, map[string]string{"aiThinking": "auto"}), http.StatusNoContent, false)
	autoState := read(first)
	autoValues := maps.Clone(resetValues)
	autoValues["aiThinking"] = "auto"
	expectValues(autoState.Values, autoValues)
	expectLanguages(autoState, "Klingon", boundaryLanguage)
	if _, ok := stored("aiTest"); ok {
		t.Fatal("changing thinking to auto kept aiTest")
	}
	checkPreserved()

	post(first, "writing-settings-partial-001", partialBody, http.StatusNoContent, true)
	final := read(first)
	if final.Revision != autoState.Revision {
		t.Fatalf("late replay changed revision: %q -> %q", autoState.Revision, final.Revision)
	}
	expectValues(final.Values, autoValues)
	expectLanguages(final, "Klingon", boundaryLanguage)
	checkPreserved()
}
