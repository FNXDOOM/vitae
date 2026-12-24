//go:build integration

package api

import (
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestProfileBasics(t *testing.T) {
	e := newTestAPI(t)
	h := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/profile/basics?profileId="
	const url = path + "profile-1"
	if e.request(t, "GET", url, nil, h).Code != 404 {
		t.Fatal("basics must default off")
	}
	e.server.config.ProfileBasics = true
	db := e.database
	db.Exec(`UPDATE "Application" SET "profileId"='profile-1' WHERE id='app-other'`)
	_, err := db.Store.ChangeApplicationStatus(t.Context(), domain.StatusChangeInput{
		ApplicationID: "app-other", ProfileID: "profile-1", To: domain.StatusSent,
		ExpectedUpdatedAt: db.Now.Add(-24 * time.Hour), Now: db.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	frozen := func() string {
		t.Helper()
		var value string
		if err := db.DB.QueryRow(`SELECT CAST(frozen AS TEXT) FROM "Application" WHERE id='app-other'`).Scan(&value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	sent := frozen()
	db.Exec(`INSERT INTO "ProfileField" ("key",value,"updatedAt") VALUES
		('website','https://example.test',CURRENT_TIMESTAMP),('photo','private-photo',CURRENT_TIMESTAMP),
		('unknown','private-extra',CURRENT_TIMESTAMP)`)
	type view struct {
		ProfileID, Revision string
		Basics              struct {
			Name, Headline, Summary, Email, DOB string
			ShowAge                             bool
			Links                               []struct{ Label, URL string }
		}
	}
	read := func(profile string) view {
		t.Helper()
		r := e.request(t, "GET", path+profile, nil, h)
		if r.Code != 200 || strings.Contains(r.Body.String(), "private-") {
			t.Fatalf("unexpected basics response %d", r.Code)
		}
		v := decodeBody[view](t, r)
		if v.ProfileID != profile || len(v.Revision) != 64 {
			t.Fatal("invalid scope or revision")
		}
		return v
	}
	first, other := read("profile-1"), read("profile-2")
	if first.Basics.Headline != "Product designer" || len(first.Basics.Links) != 1 || first.Basics.Links[0].Label != "Website" {
		t.Fatal("missing profile or legacy links")
	}
	changes := map[string]any{"headline": "Artist", "summary": "Line one\nLine two"}
	body := map[string]any{"revision": first.Revision, "changes": changes}
	post := func(key string, want int, replay bool) {
		t.Helper()
		h["Idempotency-Key"] = "profile-basics-test-" + key
		r := e.request(t, "POST", url, body, h)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("%s: %d want %d %s", key, r.Code, want, r.Body.String())
		}
	}
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	read("profile-1")
	post("reader", 403, false)
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	post("own", 204, false)
	post("own", 204, true)
	if read("profile-2").Revision != other.Revision {
		t.Fatal("private edit affected another profile")
	}
	current := read("profile-1")
	if current.Basics.Headline != "Artist" || current.Basics.Summary != changes["summary"] {
		t.Fatal("private fields not saved")
	}
	body["revision"] = current.Revision
	changes["name"] = "Shared"
	post("confirm", 400, false)
	body["confirmShared"] = true
	for field, value := range map[string]any{"name": strings.Repeat("😀", 101), "dob": "2025-02-29", "email": nil, "showAge": "true", "links": []any{nil}, "photo": "bad", "website": "bad"} {
		body["changes"] = map[string]any{field: value}
		post("invalid", 400, false)
	}
	body["changes"] = map[string]any{"name": "Shared", "email": "test@example.test", "dob": "2000-02-29", "showAge": true,
		"links": []any{map[string]string{"label": "", "url": " https://github.com/example "}, map[string]string{"label": "Empty", "url": " "}}}
	post("save", 204, false)
	post("save", 204, true)
	post("stale", 409, false)
	second := read("profile-2")
	b := second.Basics
	if b.Name != "Shared" || b.Headline != other.Basics.Headline || b.Email != "test@example.test" || b.DOB != "2000-02-29" || !b.ShowAge || len(b.Links) != 1 || b.Links[0].Label != "GitHub" || b.Links[0].URL != "https://github.com/example" {
		t.Fatal("incorrect shared basics")
	}
	body["changes"] = map[string]any{"name": "", "showAge": false, "links": []any{}}
	body["revision"] = read("profile-1").Revision
	post("save", 409, false)
	post("clear", 204, false)
	var n int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "ProfileField" WHERE "key" IN ('name','showAge','links','website','linkedin') OR value LIKE 'private-%'`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("unexpected retained fields: %d %v", n, err)
	}
	// Two simultaneous mobile edits based on the same snapshot cannot both win.
	revision := read("profile-1").Revision
	results := make(chan int, 2)
	for _, city := range []string{"Boston", "Dublin"} {
		go func() {
			headers := map[string]string{"Authorization": h["Authorization"], "Idempotency-Key": "basics-concurrent-" + city}
			results <- e.request(t, "POST", url, map[string]any{"revision": revision, "confirmShared": true, "changes": map[string]string{"city": city}}, headers).Code
		}()
	}
	a, c := <-results, <-results
	if !(a == 204 && c == 409 || a == 409 && c == 204) {
		t.Fatalf("concurrent changes: %d %d", a, c)
	}
	db.Exec(`UPDATE "PersonalToken" SET "expiresAt"=?`, db.Now.Add(-time.Hour))
	post("expired", 401, false)
	if frozen() != sent {
		t.Fatal("profile edits changed a sent snapshot")
	}
}
