//go:build integration

package api

import (
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestProfileLanguages(t *testing.T) {
	e := newTestAPI(t)
	h := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/profile/languages?profileId="
	const url = path + "profile-1"
	if e.request(t, "GET", url, nil, h).Code != 404 {
		t.Fatal("enabled by default")
	}
	e.server.config.ProfileLanguages = true
	db := e.database
	read := func(profile string) domain.ProfileLanguages {
		t.Helper()
		r := e.request(t, "GET", path+profile, nil, h)
		if r.Code != 200 {
			t.Fatalf("read: %d", r.Code)
		}
		p := decodeBody[domain.ProfileLanguages](t, r)
		if p.ProfileID != profile || len(p.Revision) != 64 || p.Items == nil {
			t.Fatal("invalid scope or projection")
		}
		return p
	}
	if e.request(t, "GET", path+"missing", nil, h).Code != 404 {
		t.Fatal("unknown profile")
	}
	initial := read("profile-1")
	body := map[string]any{"action": "ADD", "revision": initial.Revision, "name": "  Dutch  ", "level": "NATIVE"}
	post := func(key string, want int, replay bool) {
		t.Helper()
		h["Idempotency-Key"] = "language-command-" + key
		r := e.request(t, "POST", url, body, h)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("%s: got %d want %d: %s", key, r.Code, want, r.Body.String())
		}
	}
	post("confirm", 400, false)
	body["confirmShared"] = true
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	read("profile-1")
	post("reader", 403, false)
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	body["revision"] = read("profile-2").Revision
	post("scope", 409, false)
	body["revision"] = initial.Revision
	body["level"] = "C3"
	post("level", 400, false)
	body["level"] = "NATIVE"
	for _, bad := range []any{nil, " ", "\ufeff", strings.Repeat("😀", 51)} {
		body["name"] = bad
		post("name", 400, false)
	}
	body["name"] = "  Dutch  "
	post("first", 204, false)
	post("first", 204, true)
	body["name"] = "German"
	post("first", 409, false)
	post("stale", 409, false)
	current := read("profile-1")
	if len(current.Items) != 1 || current.Items[0].Name != "Dutch" {
		t.Fatal("trim or replay")
	}
	body["revision"] = current.Revision
	body["level"] = "B1"
	post("second", 204, false)
	current = read("profile-1")
	if len(current.Items) != 2 || current.Items[1].Name != "German" {
		t.Fatal("append order")
	}
	german := current.Items[1]
	db.Exec(`UPDATE "Application" SET "profileId"='profile-1' WHERE id='app-other'`)
	_, err := db.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID: "app-other", ProfileID: "profile-1", To: domain.StatusSent, ExpectedUpdatedAt: db.Now.Add(-24 * time.Hour), Now: db.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	frozen := func() string {
		var value string
		if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) FROM "Application" WHERE id='app-other'`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	sent := frozen()
	body["revision"] = current.Revision
	body["name"] = "german"
	body["level"] = "B2"
	post("duplicate", 204, false)
	german.Level = "B2"
	if other := read("profile-2"); len(other.Items) != 2 || other.Items[1] != german {
		t.Fatal("duplicate changed identity, spelling or order")
	}
	delete(body, "name")
	body["action"] = "LEVEL"
	body["id"] = german.ID
	for _, level := range []string{"C2", "C1", "A2", "A1"} {
		body["revision"] = read("profile-1").Revision
		body["level"] = level
		post(level, 204, false)
		if read("profile-2").Items[1].Level != level {
			t.Fatal("level not shared")
		}
	}
	body["revision"] = read("profile-1").Revision
	body["action"] = "REMOVE"
	post("mixed", 400, false)
	delete(body, "level")
	body["id"] = "missing"
	post("missing", 409, false)
	body["id"] = german.ID
	post("remove", 204, false)
	post("remove", 204, true)
	if len(read("profile-2").Items) != 1 || !strings.Contains(sent, "German") || frozen() != sent {
		t.Fatal("removal or frozen snapshot mismatch")
	}
	rev := read("profile-1").Revision
	results := make(chan int, 2)
	for _, name := range []string{"French", "Spanish"} {
		go func() {
			headers := map[string]string{"Authorization": h["Authorization"], "Idempotency-Key": "language-concurrent-" + name}
			results <- e.request(t, "POST", url, map[string]any{"revision": rev, "action": "ADD", "confirmShared": true, "name": name, "level": "A1"}, headers).Code
		}()
	}
	a, b := <-results, <-results
	if !(a == 204 && b == 409 || a == 409 && b == 204) {
		t.Fatalf("concurrent saves %d %d", a, b)
	}
}
