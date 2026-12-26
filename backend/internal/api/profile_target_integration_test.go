//go:build integration

package api

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestProfileTarget(t *testing.T) {
	e := newTestAPI(t)
	db := e.database
	const path = "/api/mobile/v1/profile/target?profileId="
	const url = path + "profile-1"
	writer := bearer(e.issueToken(t, false))
	reader := bearer(e.issueToken(t, true))

	if response := e.request(t, "GET", url, nil, writer); response.Code != 404 {
		t.Fatalf("disabled GET: %d %s", response.Code, response.Body.String())
	}
	if response := e.request(t, "POST", url, map[string]any{
		"revision": "disabled", "action": "SEEN",
	}, writer); response.Code != 404 {
		t.Fatalf("disabled POST: %d %s", response.Code, response.Body.String())
	}
	e.server.config.ProfileTarget = true
	if response := e.request(t, "GET", url, nil, nil); response.Code != 401 {
		t.Fatalf("unauthenticated GET: %d %s", response.Code, response.Body.String())
	}

	db.Exec(`UPDATE "Profile" SET settings=`+db.JSONPlaceholder()+` WHERE id='profile-1'`,
		`{"baseThemeId":"paper","custom":{"retained":true},"unrelated":17,"gapsDismissed":"[]"}`)
	db.Exec(`UPDATE "Profile" SET settings=`+db.JSONPlaceholder()+` WHERE id='profile-2'`,
		`{"baseThemeId":"rose","unrelated":"other-profile"}`)
	frozen := freezeProfileEntries(t, e)

	read := func(profileID string, headers map[string]string) domain.ProfileTarget {
		t.Helper()
		response := e.request(t, "GET", path+profileID, nil, headers)
		if response.Code != 200 {
			t.Fatalf("GET %s: %d %s", profileID, response.Code, response.Body.String())
		}
		got := decodeBody[domain.ProfileTarget](t, response)
		if got.ProfileID != profileID || len(got.Revision) != 64 ||
			strings.Trim(got.Revision, "0123456789abcdef") != "" {
			t.Fatalf("invalid profile-target response: %#v", got)
		}
		return got
	}
	post := func(t *testing.T, profileID string, headers map[string]string, key string, body any, want int, replay bool) {
		t.Helper()
		requestHeaders := map[string]string{
			"Authorization":   headers["Authorization"],
			"Idempotency-Key": "profile-target-" + key,
		}
		response := e.request(t, "POST", path+profileID, body, requestHeaders)
		gotReplay := response.Header().Get("Idempotency-Replayed") == "true"
		if response.Code != want || gotReplay != replay {
			t.Fatalf("%s: want %d replay=%t, got %d replay=%t body=%s",
				key, want, replay, response.Code, gotReplay, response.Body.String())
		}
	}

	defaultWorkplace := domain.Workplace{
		Modes:           []string{"ONSITE", "HYBRID", "REMOTE"},
		RadiusKM:        50,
		OtherPlaces:     []string{},
		RemoteOpenTo:    "country",
		RemoteCountries: []string{},
		Relocate:        false,
		RelocatePlaces:  []string{},
	}
	first := read("profile-1", writer)
	other := read("profile-2", writer)
	if first.Levels != nil || first.Seen || !reflect.DeepEqual(first.Workplace, defaultWorkplace) {
		t.Fatalf("unexpected profile-1 defaults: %#v", first)
	}
	if other.Levels != nil || other.Seen || !reflect.DeepEqual(other.Workplace, defaultWorkplace) {
		t.Fatalf("unexpected profile-2 defaults: %#v", other)
	}
	if read("profile-1", reader).Revision != first.Revision {
		t.Fatal("read-only token could not read the current target")
	}
	post(t, "profile-1", reader, "readonly", map[string]any{
		"revision": first.Revision, "action": "SEEN",
	}, 403, false)
	for _, suffix := range []string{"&profileId=profile-2", "&after=1"} {
		if r := e.request(t, "GET", url+suffix, nil, writer); r.Code != 400 {
			t.Fatalf("unexpected query accepted: %s: %d", suffix, r.Code)
		}
	}
	if r := e.request(t, "POST", url, map[string]string{"revision": first.Revision, "action": "SEEN"}, writer); r.Code != 400 {
		t.Fatalf("missing request key: %d", r.Code)
	}

	newWorkplace := func() map[string]any {
		return map[string]any{
			"modes":           []string{"ONSITE", "HYBRID", "REMOTE"},
			"radiusKm":        200,
			"otherPlaces":     []string{"Zurich", "Vienna"},
			"remoteOpenTo":    "countries",
			"remoteCountries": []string{"de", "nl"},
			"relocate":        true,
			"relocatePlaces":  []string{"Berlin", "Copenhagen"},
		}
	}
	workplaceRequest := func(revision string, workplace map[string]any) map[string]any {
		return map[string]any{"revision": revision, "action": "WORKPLACE", "workplace": workplace}
	}

	invalidWorkplace := func(name string, edit func(map[string]any)) struct {
		name string
		body map[string]any
	} {
		workplace := newWorkplace()
		edit(workplace)
		return struct {
			name string
			body map[string]any
		}{name: name, body: workplaceRequest(first.Revision, workplace)}
	}
	manyPlaces := make([]string, 21)
	for i := range manyPlaces {
		manyPlaces[i] = "Place"
	}
	manyCountries := make([]string, 61)
	for i := range manyCountries {
		manyCountries[i] = "de"
	}

	invalid := []struct {
		name string
		body map[string]any
	}{
		{name: "missing-revision", body: map[string]any{"action": "SEEN"}},
		{name: "missing-action", body: map[string]any{"revision": first.Revision}},
		{name: "unknown-action", body: map[string]any{"revision": first.Revision, "action": "TARGET"}},
		{name: "unknown-top-level-field", body: map[string]any{
			"revision": first.Revision, "action": "SEEN", "extra": true,
		}},
		{name: "missing-levels", body: map[string]any{"revision": first.Revision, "action": "LEVELS"}},
		{name: "missing-level-from", body: map[string]any{
			"revision": first.Revision, "action": "LEVELS", "levels": map[string]any{"to": "senior"},
		}},
		{name: "missing-level-to", body: map[string]any{
			"revision": first.Revision, "action": "LEVELS", "levels": map[string]any{"from": "mid"},
		}},
		{name: "invalid-level", body: map[string]any{
			"revision": first.Revision, "action": "LEVELS",
			"levels": map[string]any{"from": "mid", "to": "principal"},
		}},
		{name: "unknown-level-field", body: map[string]any{
			"revision": first.Revision, "action": "LEVELS",
			"levels": map[string]any{"from": "mid", "to": "senior", "extra": true},
		}},
		{name: "missing-workplace", body: map[string]any{"revision": first.Revision, "action": "WORKPLACE"}},
		invalidWorkplace("missing-relocate-places", func(workplace map[string]any) {
			delete(workplace, "relocatePlaces")
		}),
		invalidWorkplace("unknown-workplace-field", func(workplace map[string]any) {
			workplace["extra"] = true
		}),
		invalidWorkplace("empty-modes", func(workplace map[string]any) {
			workplace["modes"] = []string{}
		}),
		invalidWorkplace("too-many-modes", func(workplace map[string]any) {
			workplace["modes"] = []string{"ONSITE", "HYBRID", "REMOTE", "REMOTE"}
		}),
		invalidWorkplace("invalid-mode", func(workplace map[string]any) {
			workplace["modes"] = []string{"REMOTE", "FLEX"}
		}),
		invalidWorkplace("radius-below-range", func(workplace map[string]any) {
			workplace["radiusKm"] = 9
		}),
		invalidWorkplace("radius-above-range", func(workplace map[string]any) {
			workplace["radiusKm"] = 201
		}),
		invalidWorkplace("radius-wrong-type", func(workplace map[string]any) {
			workplace["radiusKm"] = "50"
		}),
		invalidWorkplace("blank-other-place", func(workplace map[string]any) {
			workplace["otherPlaces"] = []string{"   "}
		}),
		invalidWorkplace("long-other-place", func(workplace map[string]any) {
			workplace["otherPlaces"] = []string{strings.Repeat("x", 101)}
		}),
		invalidWorkplace("too-many-other-places", func(workplace map[string]any) {
			workplace["otherPlaces"] = manyPlaces
		}),
		invalidWorkplace("invalid-remote-open-to", func(workplace map[string]any) {
			workplace["remoteOpenTo"] = "region"
		}),
		invalidWorkplace("uppercase-country-code", func(workplace map[string]any) {
			workplace["remoteCountries"] = []string{"DE"}
		}),
		invalidWorkplace("long-country-code", func(workplace map[string]any) {
			workplace["remoteCountries"] = []string{"deu"}
		}),
		invalidWorkplace("too-many-remote-countries", func(workplace map[string]any) {
			workplace["remoteCountries"] = manyCountries
		}),
		invalidWorkplace("invalid-relocate", func(workplace map[string]any) {
			workplace["relocate"] = "yes"
		}),
		invalidWorkplace("null-relocate", func(workplace map[string]any) {
			workplace["relocate"] = nil
		}),
		invalidWorkplace("utf16-limit", func(workplace map[string]any) {
			workplace["otherPlaces"] = []string{strings.Repeat("🚲", 51)}
		}),
		invalidWorkplace("too-many-relocate-places", func(workplace map[string]any) {
			workplace["relocatePlaces"] = manyPlaces
		}),
	}
	for _, test := range invalid {
		t.Run("invalid/"+test.name, func(t *testing.T) {
			post(t, "profile-1", writer, "invalid-"+test.name, test.body, 400, false)
		})
	}
	if unchanged := read("profile-1", writer); unchanged.Revision != first.Revision ||
		unchanged.Levels != nil || unchanged.Seen || !reflect.DeepEqual(unchanged.Workplace, defaultWorkplace) {
		t.Fatalf("invalid requests changed target: %#v", unchanged)
	}

	levelsBody := map[string]any{
		"revision": first.Revision,
		"action":   "LEVELS",
		"levels":   map[string]string{"from": "senior", "to": "mid"},
	}
	post(t, "profile-1", writer, "levels", levelsBody, 204, false)
	post(t, "profile-1", writer, "levels", levelsBody, 204, true)
	afterLevels := read("profile-1", writer)
	if afterLevels.Revision == first.Revision || afterLevels.Levels == nil ||
		afterLevels.Levels.From != "mid" || afterLevels.Levels.To != "senior" ||
		afterLevels.Seen || !reflect.DeepEqual(afterLevels.Workplace, defaultWorkplace) {
		t.Fatalf("levels were not ordered and saved correctly: %#v", afterLevels)
	}

	conflictingLevels := map[string]any{
		"revision": afterLevels.Revision,
		"action":   "LEVELS",
		"levels":   map[string]string{"from": "junior", "to": "mid"},
	}
	post(t, "profile-1", writer, "levels", conflictingLevels, 409, false)
	post(t, "profile-1", writer, "stale-workplace", workplaceRequest(first.Revision, newWorkplace()), 409, false)

	answers := newWorkplace()
	answers["otherPlaces"] = []string{"  Zurich ", "Vienna"}
	workplaceBody := workplaceRequest(afterLevels.Revision, answers)
	post(t, "profile-1", writer, "workplace", workplaceBody, 204, false)
	post(t, "profile-1", writer, "workplace", workplaceBody, 204, true)
	post(t, "profile-1", writer, "workplace", workplaceRequest(afterLevels.Revision, newWorkplace()), 409, false)
	afterWorkplace := read("profile-1", writer)
	wantWorkplace := domain.Workplace{
		Modes:           []string{"ONSITE", "HYBRID", "REMOTE"},
		RadiusKM:        200,
		OtherPlaces:     []string{"Zurich", "Vienna"},
		RemoteOpenTo:    "countries",
		RemoteCountries: []string{"de", "nl"},
		Relocate:        true,
		RelocatePlaces:  []string{"Berlin", "Copenhagen"},
	}
	if afterWorkplace.Revision == afterLevels.Revision || afterWorkplace.Levels == nil ||
		afterWorkplace.Levels.From != "mid" || afterWorkplace.Levels.To != "senior" ||
		!afterWorkplace.Seen || !reflect.DeepEqual(afterWorkplace.Workplace, wantWorkplace) {
		t.Fatalf("workplace save did not persist complete target and mark seen: %#v", afterWorkplace)
	}

	// A retry remains a replay even after later edits; it must not restore its old state.
	post(t, "profile-1", writer, "levels", levelsBody, 204, true)
	delayedReplay := read("profile-1", writer)
	if delayedReplay.Revision != afterWorkplace.Revision ||
		!reflect.DeepEqual(delayedReplay, afterWorkplace) {
		t.Fatalf("delayed replay changed the current target: %#v", delayedReplay)
	}

	if unchangedOther := read("profile-2", writer); !reflect.DeepEqual(unchangedOther, other) {
		t.Fatalf("profile-1 write changed profile-2 target: before=%#v after=%#v", other, unchangedOther)
	}
	seenOtherBody := map[string]any{"revision": other.Revision, "action": "SEEN"}
	post(t, "profile-2", writer, "seen-profile-2", seenOtherBody, 204, false)
	seenOther := read("profile-2", writer)
	if !seenOther.Seen || seenOther.Revision == other.Revision ||
		seenOther.Levels != nil || !reflect.DeepEqual(seenOther.Workplace, defaultWorkplace) {
		t.Fatalf("SEEN changed unexpected profile-2 target fields: %#v", seenOther)
	}
	post(t, "profile-2", writer, "seen-profile-2-again", map[string]any{
		"revision": seenOther.Revision, "action": "SEEN",
	}, 204, false)
	seenOtherAgain := read("profile-2", writer)
	if !seenOtherAgain.Seen || seenOtherAgain.Revision != seenOther.Revision {
		t.Fatalf("SEEN rewrote an already-seen target: %#v", seenOtherAgain)
	}
	if finalProfileOne := read("profile-1", writer); !reflect.DeepEqual(finalProfileOne, afterWorkplace) {
		t.Fatalf("profile-2 SEEN changed profile-1 target: %#v", finalProfileOne)
	}

	settingsText := ""
	if err := db.DB.QueryRow(`SELECT CAST(settings AS TEXT) FROM "Profile" WHERE id='profile-1'`).Scan(&settingsText); err != nil {
		t.Fatal(err)
	}
	var settings map[string]any
	if err := json.Unmarshal([]byte(settingsText), &settings); err != nil {
		t.Fatal(err)
	}
	custom, ok := settings["custom"].(map[string]any)
	if settings["baseThemeId"] != "paper" || settings["unrelated"] != float64(17) ||
		settings["gapsDismissed"] != "[]" || !ok || custom["retained"] != true {
		t.Fatalf("profile-target write lost unrelated profile settings: %#v", settings)
	}
	if frozenProfileEntries(t, e) != frozen {
		t.Fatal("profile-target write rewrote a frozen sent snapshot")
	}

	e.server.config.ProfileTarget = false
	if response := e.request(t, "GET", url, nil, writer); response.Code != 404 {
		t.Fatalf("disabled GET after writes: %d %s", response.Code, response.Body.String())
	}
	if response := e.request(t, "POST", url, map[string]any{
		"revision": afterWorkplace.Revision, "action": "SEEN",
	}, writer); response.Code != 404 {
		t.Fatalf("disabled POST after writes: %d %s", response.Code, response.Body.String())
	}
}

func TestProfileTargetConcurrent(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.ProfileTarget = true
	token := e.issueToken(t, false)
	const path = "/api/mobile/v1/profile/target?profileId=profile-1"
	read := func() domain.ProfileTarget {
		return decodeBody[domain.ProfileTarget](t, e.request(t, "GET", path, nil, bearer(token)))
	}
	db := e.database
	db.Exec(`UPDATE "Profile" SET workplace=`+db.JSONPlaceholder()+`,"levelFrom"='legacy',"levelTo"='mid' WHERE id='profile-1'`, `{"modes":["REMOTE"]}`)
	initial := read()
	if initial.Levels != nil || len(initial.Workplace.Modes) != 3 || initial.Workplace.RadiusKM != 50 {
		t.Fatalf("invalid legacy fallback: %+v", initial)
	}
	// A browser edit can share the previous millisecond and still project
	// as default answers. The raw value must invalidate the old revision.
	db.Exec(`UPDATE "Profile" SET workplace=`+db.JSONPlaceholder()+` WHERE id='profile-1'`, `{"modes":[]}`)
	current := read()
	if initial.Revision == current.Revision {
		t.Fatal("missed legacy change")
	}
	results := make(chan int, 2)
	for _, level := range []string{"junior", "lead"} {
		go func() {
			h := bearer(token)
			h["Idempotency-Key"] = "competing-level-" + level
			results <- e.request(t, "POST", path, map[string]any{"action": "LEVELS", "revision": current.Revision, "levels": domain.ProfileLevels{From: level, To: level}}, h).Code
		}()
	}
	a, b := <-results, <-results
	if !(a == 204 && b == 409 || a == 409 && b == 204) {
		t.Fatalf("competing writes: %d %d", a, b)
	}
	saved := read()
	if saved.Levels == nil || saved.Levels.From != saved.Levels.To || saved.Seen {
		t.Fatalf("inconsistent saved target: %+v", saved)
	}
	var raw string
	if err := db.DB.QueryRow(`SELECT CAST(workplace AS TEXT) FROM "Profile" WHERE id='profile-1'`).Scan(&raw); err != nil || strings.ReplaceAll(raw, " ", "") != `{"modes":[]}` {
		t.Fatalf("levels overwrote legacy workplace: %s %v", raw, err)
	}
}
