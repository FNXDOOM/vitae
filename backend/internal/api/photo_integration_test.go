//go:build integration

package api

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func testCrop(t *testing.T, width int) string {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, width, 960)), nil); err != nil {
		t.Fatal(err)
	}
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

func TestProfilePhoto(t *testing.T) {
	e := newTestAPI(t)
	h := bearer(e.pairDevice(t))
	const path = "/api/mobile/v1/profile/photo?profileId="
	const url = path + "profile-1"
	if e.request(t, "GET", url, nil, h).Code != 404 {
		t.Fatal("enabled by default")
	}
	e.server.config.ProfilePhoto = true
	db := e.database
	read := func(profile string) domain.ProfilePhoto {
		t.Helper()
		r := e.request(t, "GET", path+profile, nil, h)
		if r.Code != 200 {
			t.Fatalf("read: %d", r.Code)
		}
		p := decodeBody[domain.ProfilePhoto](t, r)
		if p.ProfileID != profile || len(p.Revision) != 64 {
			t.Fatal("invalid scope")
		}
		return p
	}
	if e.request(t, "GET", path+"missing", nil, h).Code != 404 {
		t.Fatal("unknown profile")
	}
	initial := read("profile-1")
	if initial.Src != "" || !initial.OnResumes {
		t.Fatal("bad defaults")
	}
	src := testCrop(t, 720)
	body := map[string]any{"action": "SAVE", "revision": initial.Revision, "src": src, "onResumes": false}
	post := func(key string, want int, replayed bool) {
		t.Helper()
		h["Idempotency-Key"] = "photo-command-test-" + key
		r := e.request(t, "POST", url, body, h)
		if r.Code != want || (r.Header().Get("Idempotency-Replayed") == "true") != replayed {
			t.Fatalf("%s: got %d want %d", key, r.Code, want)
		}
	}
	post("confirm", 400, false)
	body["confirmShared"] = true
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	read("profile-1")
	post("reader", 403, false)
	db.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	for _, bad := range []string{"https://example.invalid/p", "data:image/jpeg;base64,/9j/", testCrop(t, 719), src + strings.Repeat("a", 700001-len(src))} {
		body["src"] = bad
		post("invalid", 400, false)
	}
	body["src"] = src
	body["revision"] = read("profile-2").Revision
	post("scope", 409, false)
	body["revision"] = initial.Revision
	post("save", 204, false)
	post("save", 204, true)
	post("stale", 409, false)
	if p := read("profile-2"); p.Src != src || p.OnResumes {
		t.Fatal("missing shared photo")
	}
	body["revision"] = read("profile-1").Revision
	delete(body, "src")
	body["action"] = "VISIBILITY"
	body["onResumes"] = true
	post("save", 409, false)
	post("show", 204, false)
	shown := read("profile-1")
	if shown.Src != src || !shown.OnResumes {
		t.Fatal("show changed photo")
	}
	body["revision"] = shown.Revision
	body["action"] = "REMOVE"
	delete(body, "onResumes")
	db.Exec(`UPDATE "ProfileField" SET value=? WHERE "key"='photo'`, testCrop(t, 480))
	post("remove", 409, false)
	legacy := read("profile-1")
	if legacy.Src == "" {
		t.Fatal("legacy photo hidden")
	}
	body["revision"] = legacy.Revision
	post("remove", 204, false)
	post("remove", 204, true)
	if read("profile-2").Src != "" {
		t.Fatal("photo survived removal")
	}
	body = map[string]any{"revision": read("profile-1").Revision, "action": "RESTORE", "src": legacy.Src, "onResumes": false, "confirmShared": true, "removalKey": "photo-command-test-remove"}
	post("changed-visibility", 409, false)
	body["onResumes"] = true
	body["src"] = src
	post("wrong-source", 409, false)
	body["src"] = legacy.Src
	post("undo", 204, false)
	post("undo", 204, true)
	if got := read("profile-2"); got.Src != legacy.Src || !got.OnResumes {
		t.Fatal("legacy source or visibility not restored")
	}
	db.Exec(`DELETE FROM "ProfileField" WHERE "key"='photo'`)
	post("consumed", 409, false)
}
