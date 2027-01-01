//go:build integration

package api

import (
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestWritingGuidance(t *testing.T) {
	e, first, second := browserSettingsFixture(t)
	const path = "/api/browser/v1/writing-guidance"
	web := domain.Identity{Web: true}
	if e.server.capabilities(web)["settings.guidance"] {
		t.Fatal("disabled guidance advertised")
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

	e.server.config.WritingSettings = true
	if !e.server.capabilities(web)["settings.writing"] || e.server.capabilities(web)["settings.guidance"] {
		t.Fatal("guidance enabled with writing settings")
	}
	if r := e.request(t, http.MethodGet, path, nil, first); r.Code != http.StatusNotFound {
		t.Fatalf("guidance independent of writing settings: %d %s", r.Code, r.Body)
	}
	e.server.config.WritingSettings = false
	e.server.config.WritingGuidance = true
	if !e.server.capabilities(web)["settings.guidance"] || e.server.capabilities(web)["settings.writing"] || e.server.capabilities(domain.Identity{})["settings.guidance"] {
		t.Fatal("unexpected guidance capability")
	}
	if r := e.request(t, http.MethodGet, "/api/browser/v1/writing-settings", nil, first); r.Code != http.StatusNotFound {
		t.Fatalf("writing settings independent of guidance: %d %s", r.Code, r.Body)
	}

	stamp := e.database.Now.Add(-time.Hour)
	insert := func(key, value string) {
		e.database.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES (?,?,?)`, key, value, stamp)
	}
	unrelated := map[string]string{
		"provider":         "LOCAL",
		"baseUrl":          "http://127.0.0.1:11434",
		"model":            "fixture-guidance-model",
		"apiKeyEnc":        "keep-encrypted-guidance-credential",
		"scoringProvider":  "OPENAI",
		"strict":           "false",
		"paper":            "LETTER",
		"unrelatedSetting": "keep-me",
		"aiTest":           `{"at":"2026-12-19T11:00:00.000Z","ok":true}`,
	}
	for key, value := range unrelated {
		insert(key, value)
	}
	insert("guidance", `{"house-style":{"text":"Keep it short.","from":1},"future-task":{"text":"Keep future guidance.","from":9}}`)

	readRaw := func(key string) (string, bool) {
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
	readGuidance := func() map[string]any {
		t.Helper()
		raw, ok := readRaw("guidance")
		if !ok {
			t.Fatal("guidance setting missing")
		}
		var value map[string]any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			t.Fatalf("stored guidance = %q: %v", raw, err)
		}
		return value
	}
	checkUnrelated := func() {
		t.Helper()
		for key, want := range unrelated {
			if got, ok := readRaw(key); !ok || got != want {
				t.Fatalf("unrelated setting %s = %q, present=%t; want %q", key, got, ok, want)
			}
		}
	}
	houseJSON := map[string]any{"text": "Keep it short.", "from": float64(1)}
	futureJSON := map[string]any{"text": "Keep future guidance.", "from": float64(9)}
	checkOtherGuidance := func() {
		t.Helper()
		g := readGuidance()
		if !reflect.DeepEqual(g["house-style"], houseJSON) || !reflect.DeepEqual(g["future-task"], futureJSON) {
			t.Fatalf("other guidance changed: %v", g)
		}
	}
	checkPreserved := func() {
		t.Helper()
		checkUnrelated()
		checkOtherGuidance()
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

	type guidanceOverride struct {
		Text string `json:"text"`
		From int    `json:"from"`
	}
	type guidanceItem struct {
		Key     string            `json:"key"`
		Name    string            `json:"name"`
		About   string            `json:"about"`
		Group   string            `json:"group"`
		Version int               `json:"version"`
		Own     string            `json:"own"`
		Mine    *guidanceOverride `json:"mine"`
	}
	type guidanceView struct {
		Revision string         `json:"revision"`
		Items    []guidanceItem `json:"items"`
	}
	groups := map[string]string{}
	for _, key := range []string{"tailor-resume", "write-cover-letter", "write-email", "regenerate-unit", "refine-chat", "answer-question", "write-message", "draft-reply", "prepare-interview", "daily-note"} {
		groups[key] = "prompts"
	}
	for _, key := range []string{"tone:WARM", "tone:DIRECT", "tone:FORMAL", "creativity:FAITHFUL", "creativity:BALANCED", "creativity:EXPRESSIVE", "house-style", "letter-approach"} {
		groups[key] = "shared"
	}
	read := func(headers map[string]string) guidanceView {
		t.Helper()
		r := e.request(t, http.MethodGet, path, nil, headers)
		if r.Code != http.StatusOK {
			t.Fatalf("GET writing guidance: %d %s", r.Code, r.Body)
		}
		for _, hidden := range []string{unrelated["apiKeyEnc"], unrelated["model"], unrelated["unrelatedSetting"], "future-task", "Keep future guidance."} {
			if strings.Contains(r.Body.String(), hidden) {
				t.Fatalf("GET writing guidance exposed %q", hidden)
			}
		}
		v := decodeBody[guidanceView](t, r)
		if len(v.Revision) != 64 || strings.ToLower(v.Revision) != v.Revision {
			t.Fatalf("revision = %q, want 64 lowercase hex characters", v.Revision)
		}
		if _, err := hex.DecodeString(v.Revision); err != nil {
			t.Fatalf("revision = %q: %v", v.Revision, err)
		}
		if len(v.Items) != len(groups) {
			t.Fatalf("guidance items = %d, want %d: %s", len(v.Items), len(groups), r.Body)
		}
		seen := map[string]bool{}
		for _, item := range v.Items {
			group, ok := groups[item.Key]
			if !ok || seen[item.Key] || item.Group != group || item.Version != 1 || item.Name == "" || item.About == "" || item.Own == "" {
				t.Fatalf("invalid guidance item: %+v", item)
			}
			seen[item.Key] = true
		}
		return v
	}
	checkMines := func(v guidanceView, want map[string]guidanceOverride) {
		t.Helper()
		for _, item := range v.Items {
			expected, ok := want[item.Key]
			if !ok {
				if item.Mine != nil {
					t.Fatalf("%s mine = %+v, want null", item.Key, item.Mine)
				}
				continue
			}
			if item.Mine == nil || *item.Mine != expected || expected.From != item.Version {
				t.Fatalf("%s mine = %+v, version=%d; want %+v from version %d", item.Key, item.Mine, item.Version, expected, item.Version)
			}
		}
	}

	initial := read(first)
	if other := read(second); other.Revision != initial.Revision {
		t.Fatal("another browser read a different guidance state")
	}
	houseMine := guidanceOverride{Text: "Keep it short.", From: 1}
	checkMines(initial, map[string]guidanceOverride{"house-style": houseMine})
	ownBefore := map[string]string{}
	for _, item := range initial.Items {
		ownBefore[item.Key] = item.Own
	}
	checkOwn := func(v guidanceView) {
		t.Helper()
		for _, item := range v.Items {
			if item.Own != ownBefore[item.Key] {
				t.Fatalf("%s own guidance changed", item.Key)
			}
		}
	}

	editBody := func(revision, key string, text any) map[string]any {
		return map[string]any{"revision": revision, "confirm": true, "key": key, "text": text}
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
			t.Fatalf("POST writing guidance: status=%d replay=%q body=%s; want status=%d replay=%t", r.Code, r.Header().Get("Idempotency-Replayed"), r.Body, want, replay)
		}
	}

	noOrigin := maps.Clone(first)
	delete(noOrigin, "Origin")
	post(noOrigin, "writing-guidance-no-origin-001", editBody(initial.Revision, "refine-chat", "Should not save."), http.StatusForbidden, false)
	validEdit := editBody(initial.Revision, "refine-chat", "Valid edit.")
	post(first, "", validEdit, http.StatusBadRequest, false)
	post(first, "short-key", validEdit, http.StatusBadRequest, false)
	post(first, "writing guidance key with spaces", validEdit, http.StatusBadRequest, false)
	post(first, "writing-guidance-stale-001", editBody(strings.Repeat("0", 64), "refine-chat", "Valid edit."), http.StatusConflict, false)

	invalidSeq := 0
	reject := func(name string, body any) {
		t.Helper()
		invalidSeq++
		headers := maps.Clone(first)
		headers["Idempotency-Key"] = fmt.Sprintf("writing-guidance-invalid-%03d", invalidSeq)
		r := e.request(t, http.MethodPost, path, body, headers)
		if r.Code != http.StatusBadRequest || r.Header().Get("Idempotency-Replayed") != "" {
			t.Fatalf("%s: status=%d replay=%q body=%s", name, r.Code, r.Header().Get("Idempotency-Replayed"), r.Body)
		}
	}
	for _, tc := range []struct {
		name string
		body any
	}{
		{name: "malformed json", body: `{"revision":`},
		{name: "missing revision", body: map[string]any{"confirm": true, "key": "refine-chat", "text": "Valid edit."}},
		{name: "malformed revision", body: editBody("not-a-revision", "refine-chat", "Valid edit.")},
		{name: "non-hex revision", body: editBody(strings.Repeat("z", 64), "refine-chat", "Valid edit.")},
		{name: "uppercase revision", body: editBody(strings.Repeat("A", 64), "refine-chat", "Valid edit.")},
		{name: "missing confirm", body: map[string]any{"revision": initial.Revision, "key": "refine-chat", "text": "Valid edit."}},
		{name: "confirm false", body: map[string]any{"revision": initial.Revision, "confirm": false, "key": "refine-chat", "text": "Valid edit."}},
		{name: "confirm wrong type", body: map[string]any{"revision": initial.Revision, "confirm": "true", "key": "refine-chat", "text": "Valid edit."}},
		{name: "duplicate confirmation", body: json.RawMessage(`{"revision":"` + initial.Revision + `","confirm":false,"confirm":true,"key":"refine-chat","text":"Valid edit."}`)},
		{name: "unknown top-level field", body: map[string]any{"revision": initial.Revision, "confirm": true, "key": "refine-chat", "text": "Valid edit.", "extra": true}},
		{name: "missing key", body: map[string]any{"revision": initial.Revision, "confirm": true, "text": "Valid edit."}},
		{name: "null key", body: map[string]any{"revision": initial.Revision, "confirm": true, "key": nil, "text": "Valid edit."}},
		{name: "empty key", body: editBody(initial.Revision, "", "Valid edit.")},
		{name: "unknown key", body: editBody(initial.Revision, "not-a-guidance-key", "Valid edit.")},
		{name: "non-string key", body: map[string]any{"revision": initial.Revision, "confirm": true, "key": 7, "text": "Valid edit."}},
		{name: "missing text", body: map[string]any{"revision": initial.Revision, "confirm": true, "key": "refine-chat"}},
		{name: "null text", body: map[string]any{"revision": initial.Revision, "confirm": true, "key": "refine-chat", "text": nil}},
		{name: "non-string text", body: map[string]any{"revision": initial.Revision, "confirm": true, "key": "refine-chat", "text": 7}},
		{name: "nul text", body: editBody(initial.Revision, "refine-chat", "a\u0000b")},
		{name: "unpaired surrogate", body: json.RawMessage(`{"revision":"` + initial.Revision + `","confirm":true,"key":"refine-chat","text":"\ud800"}`)},
		{name: "over 4000 UTF-16 units", body: editBody(initial.Revision, "refine-chat", strings.Repeat("x", 4001))},
		{name: "astral over 4000 UTF-16 units", body: editBody(initial.Revision, "refine-chat", strings.Repeat("𐐷", 2001))},
	} {
		reject(tc.name, tc.body)
	}

	unchanged := read(first)
	if unchanged.Revision != initial.Revision {
		t.Fatalf("rejected writes changed revision: %q -> %q", initial.Revision, unchanged.Revision)
	}
	checkMines(unchanged, map[string]guidanceOverride{"house-style": houseMine})
	checkOwn(unchanged)
	checkPreserved()
	if _, ok := readGuidance()["refine-chat"]; ok {
		t.Fatal("rejected writes stored refine-chat guidance")
	}

	save := editBody(initial.Revision, "refine-chat", "  Keep replies to one line.  ")
	post(first, "writing-guidance-refine-001", save, http.StatusNoContent, false)
	saved := read(second)
	if saved.Revision == initial.Revision {
		t.Fatal("saving guidance did not change revision")
	}
	refineMine := guidanceOverride{Text: "Keep replies to one line.", From: 1}
	checkMines(saved, map[string]guidanceOverride{"house-style": houseMine, "refine-chat": refineMine})
	checkOwn(saved)
	if g := readGuidance(); !reflect.DeepEqual(g["refine-chat"], map[string]any{"text": "Keep replies to one line.", "from": float64(1)}) {
		t.Fatalf("stored refine-chat guidance = %v", g["refine-chat"])
	}
	checkPreserved()

	post(first, "writing-guidance-refine-001", save, http.StatusNoContent, true)
	replayed := read(first)
	if replayed.Revision != saved.Revision {
		t.Fatal("replay changed guidance revision")
	}
	checkMines(replayed, map[string]guidanceOverride{"house-style": houseMine, "refine-chat": refineMine})
	post(second, "writing-guidance-refine-001", save, http.StatusConflict, false)
	post(first, "writing-guidance-refine-001", editBody(saved.Revision, "refine-chat", "Different text."), http.StatusConflict, false)
	post(first, "writing-guidance-stale-002", editBody(initial.Revision, "refine-chat", "Stale edit."), http.StatusConflict, false)
	afterRejected := read(first)
	if afterRejected.Revision != saved.Revision {
		t.Fatalf("rejected receipt changed revision: %q -> %q", saved.Revision, afterRejected.Revision)
	}
	checkMines(afterRejected, map[string]guidanceOverride{"house-style": houseMine, "refine-chat": refineMine})
	checkPreserved()

	boundary := strings.Repeat("𐐷", 2000)
	post(first, "writing-guidance-limit-001", editBody(saved.Revision, "daily-note", " \n\t"+boundary+"\r\n "), http.StatusNoContent, false)
	bounded := read(first)
	if bounded.Revision == saved.Revision {
		t.Fatal("saving boundary guidance did not change revision")
	}
	dailyMine := guidanceOverride{Text: boundary, From: 1}
	checkMines(bounded, map[string]guidanceOverride{"house-style": houseMine, "refine-chat": refineMine, "daily-note": dailyMine})
	checkOwn(bounded)
	if g := readGuidance(); !reflect.DeepEqual(g["daily-note"], map[string]any{"text": boundary, "from": float64(1)}) {
		t.Fatalf("stored daily-note guidance = %v", g["daily-note"])
	}
	checkPreserved()

	post(first, "writing-guidance-restore-001", editBody(bounded.Revision, "refine-chat", " \t\n "), http.StatusNoContent, false)
	restoredRefine := read(second)
	if restoredRefine.Revision == bounded.Revision {
		t.Fatal("restoring guidance did not change revision")
	}
	checkMines(restoredRefine, map[string]guidanceOverride{"house-style": houseMine, "daily-note": dailyMine})
	checkOwn(restoredRefine)
	g := readGuidance()
	if _, ok := g["refine-chat"]; ok {
		t.Fatal("restoring refine-chat kept its guidance")
	}
	if !reflect.DeepEqual(g["daily-note"], map[string]any{"text": boundary, "from": float64(1)}) {
		t.Fatal("restoring refine-chat changed daily-note guidance")
	}
	checkPreserved()

	post(first, "writing-guidance-restore-002", editBody(restoredRefine.Revision, "daily-note", "  "+ownBefore["daily-note"]+"\n"), http.StatusNoContent, false)
	restored := read(first)
	if restored.Revision == restoredRefine.Revision {
		t.Fatal("restoring default guidance did not change revision")
	}
	checkMines(restored, map[string]guidanceOverride{"house-style": houseMine})
	checkOwn(restored)
	g = readGuidance()
	if _, ok := g["daily-note"]; ok {
		t.Fatal("restoring default daily-note kept its guidance")
	}
	if _, ok := g["refine-chat"]; ok {
		t.Fatal("restoring daily-note restored refine-chat guidance")
	}
	checkPreserved()

	post(first, "writing-guidance-refine-001", save, http.StatusNoContent, true)
	final := read(first)
	if final.Revision != restored.Revision {
		t.Fatalf("late replay changed revision: %q -> %q", restored.Revision, final.Revision)
	}
	checkMines(final, map[string]guidanceOverride{"house-style": houseMine})
	checkOwn(final)
	checkPreserved()
	if err := e.database.Store.EndWebSession(t.Context(), second[webScopeHeader]); err != nil {
		t.Fatal(err)
	}
	post(second, "writing-guidance-revoked", editBody(final.Revision, "refine-chat", "Invalid session."), http.StatusUnauthorized, false)

	for i, corrupt := range []string{
		`{`,
		`[]`,
		`{"house-style":"bad"}`,
		`{"house-style":{"text":"x","from":0}}`,
		`{"house-style":{"text":"x"}}`,
	} {
		e.database.Exec(`UPDATE "Setting" SET value=? WHERE "key"='guidance'`, corrupt)
		if r := e.request(t, http.MethodGet, path, nil, first); r.Code != http.StatusConflict {
			t.Fatalf("corrupt guidance %q GET: %d %s; want 409", corrupt, r.Code, r.Body)
		}
		post(first, fmt.Sprintf("writing-guidance-corrupt-%03d", i), editBody(restored.Revision, "refine-chat", "Valid text."), http.StatusConflict, false)
		if raw, ok := readRaw("guidance"); !ok || raw != corrupt {
			t.Fatalf("corrupt guidance %q was overwritten: present=%t value=%q", corrupt, ok, raw)
		}
		checkUnrelated()
	}
}
