//go:build integration

package api

import (
	"strings"
	"testing"
)

type profileManagementView struct {
	ProfileID    string `json:"profileId"`
	Name         string `json:"name"`
	Revision     string `json:"revision"`
	Applications int    `json:"applications"`
	Searches     int    `json:"searches"`
	FallbackName string `json:"fallbackName"`
	CanDelete    bool   `json:"canDelete"`
}

type profileManagementResult struct {
	ProfileID string `json:"profileId"`
}

func TestProfileManagement(t *testing.T) {
	t.Run("access validation and edits", testProfileManagementEdits)
	t.Run("deletion reassignment and last-profile guard", testProfileManagementDeletion)
}

func testProfileManagementEdits(t *testing.T) {
	t.Helper()
	e := newTestAPI(t)
	db := e.database
	db.Exec(`DELETE FROM "Profile" WHERE id='first'`)
	const endpoint = "/api/mobile/v1/profiles/manage?profileId="
	const path = endpoint + "profile-1"
	writer := bearer(e.issueToken(t, false))
	reader := bearer(e.issueToken(t, true))

	// Deletion cannot make the management endpoint available by itself.
	e.server.config.ProfileDeletion = true
	if response := e.request(t, "GET", path, nil, writer); response.Code != 404 {
		t.Fatalf("disabled GET: %d %s", response.Code, response.Body.String())
	}
	if response := e.request(t, "POST", path, map[string]any{
		"revision": "disabled", "action": "RENAME", "name": "Hidden",
	}, map[string]string{"Authorization": writer["Authorization"], "Idempotency-Key": "disabled"}); response.Code != 404 {
		t.Fatalf("disabled POST: %d %s", response.Code, response.Body.String())
	}

	e.server.config.ProfileManagement = true
	e.server.config.ProfileDeletion = false
	db.Exec(`INSERT INTO "AgentSearch" (id,"profileId",name,query,"updatedAt")
		VALUES ('profile-search','profile-1','Profile search',`+db.JSONPlaceholder()+`,?)`,
		`{"keywords":"design"}`, db.Now)

	if response := e.request(t, "GET", path, nil, nil); response.Code != 401 {
		t.Fatalf("unauthenticated GET: %d %s", response.Code, response.Body.String())
	}
	if response := e.request(t, "POST", path, map[string]any{
		"revision": "unauthenticated", "action": "RENAME", "name": "Hidden",
	}, map[string]string{"Idempotency-Key": "profile-management-unauthenticated"}); response.Code != 401 {
		t.Fatalf("unauthenticated POST: %d %s", response.Code, response.Body.String())
	}
	read := func(t *testing.T, profileID string, headers map[string]string) profileManagementView {
		t.Helper()
		response := e.request(t, "GET", endpoint+profileID, nil, headers)
		if response.Code != 200 {
			t.Fatalf("GET %s: %d %s", profileID, response.Code, response.Body.String())
		}
		got := decodeBody[profileManagementView](t, response)
		if got.ProfileID != profileID || !validProfileManagementRevision(got.Revision) {
			t.Fatalf("invalid profile-management response: %#v", got)
		}
		return got
	}
	post := func(t *testing.T, profileID, key string, body any, headers map[string]string, want int, replay bool) string {
		t.Helper()
		requestHeaders := map[string]string{
			"Authorization": headers["Authorization"],
		}
		if key != "" {
			requestHeaders["Idempotency-Key"] = "profile-management-" + key
		}
		response := e.request(t, "POST", endpoint+profileID, body, requestHeaders)
		gotReplay := response.Header().Get("Idempotency-Replayed") == "true"
		if response.Code != want || gotReplay != replay {
			t.Fatalf("%s: want %d replay=%t, got %d replay=%t body=%s",
				key, want, replay, response.Code, gotReplay, response.Body.String())
		}
		if want != 200 {
			return ""
		}
		return decodeBody[profileManagementResult](t, response).ProfileID
	}

	initial := read(t, "profile-1", writer)
	if initial.Name != "Backend" || initial.Applications != 1 || initial.Searches != 1 ||
		initial.FallbackName != "Frontend" || !initial.CanDelete {
		t.Fatalf("unexpected profile-management details: %#v", initial)
	}
	if got := read(t, "profile-1", reader); got.Revision != initial.Revision {
		t.Fatal("read-only token could not read profile-management details")
	}
	post(t, "profile-1", "readonly", map[string]any{
		"revision": initial.Revision, "action": "RENAME", "name": "No write",
	}, reader, 403, false)
	if response := e.request(t, "GET", endpoint+"missing-profile", nil, writer); response.Code != 404 {
		t.Fatalf("missing profile: %d %s", response.Code, response.Body.String())
	}
	for _, suffix := range []string{"&extra=1", "&profileId=profile-2"} {
		if response := e.request(t, "GET", path+suffix, nil, writer); response.Code != 400 {
			t.Fatalf("unexpected query accepted (%s): %d %s", suffix, response.Code, response.Body.String())
		}
	}

	if response := e.request(t, "POST", path, map[string]any{
		"revision": initial.Revision, "action": "RENAME", "name": "No key",
	}, writer); response.Code != 400 {
		t.Fatalf("missing idempotency key: %d %s", response.Code, response.Body.String())
	}
	if response := e.request(t, "POST", path, "{", map[string]string{
		"Authorization": writer["Authorization"], "Idempotency-Key": "profile-management-malformed",
	}); response.Code != 400 {
		t.Fatalf("malformed JSON: %d %s", response.Code, response.Body.String())
	}
	invalid := []struct {
		name string
		body map[string]any
	}{
		{name: "missing-revision", body: map[string]any{"action": "RENAME", "name": "New name"}},
		{name: "missing-action", body: map[string]any{"revision": initial.Revision, "name": "New name"}},
		{name: "unknown-action", body: map[string]any{"revision": initial.Revision, "action": "MERGE"}},
		{name: "long-name", body: map[string]any{"revision": initial.Revision, "action": "COPY", "name": strings.Repeat("😀", 31)}},
		{name: "nul", body: map[string]any{"revision": initial.Revision, "action": "RENAME", "name": "a\x00b"}},
		{name: "translation", body: map[string]any{"revision": initial.Revision, "action": "COPY", "name": "Copy", "language": "French"}},
		{name: "unknown-field", body: map[string]any{
			"revision": initial.Revision, "action": "RENAME", "name": "New name", "extra": true,
		}},
		{name: "create-missing-name", body: map[string]any{"revision": initial.Revision, "action": "CREATE"}},
		{name: "blank-name", body: map[string]any{
			"revision": initial.Revision, "action": "RENAME", "name": "   ",
		}},
		{name: "create-missing-levels", body: map[string]any{
			"revision": initial.Revision, "action": "CREATE", "name": "New profile",
		}},
		{name: "invalid-level", body: map[string]any{
			"revision": initial.Revision, "action": "CREATE", "name": "New profile",
			"levels": map[string]string{"from": "junior", "to": "principal"},
		}},
		{name: "unknown-level-field", body: map[string]any{
			"revision": initial.Revision, "action": "CREATE", "name": "New profile",
			"levels": map[string]any{"from": "junior", "to": "lead", "extra": true},
		}},
	}
	for _, test := range invalid {
		t.Run("invalid/"+test.name, func(t *testing.T) {
			post(t, "profile-1", "invalid-"+test.name, test.body, writer, 400, false)
		})
	}

	create := map[string]any{
		"revision": initial.Revision,
		"action":   "CREATE",
		"name":     "  Search Profile  ",
		"levels":   map[string]string{"from": "lead", "to": "junior"},
	}
	createdID := post(t, "profile-1", "create", create, writer, 200, false)
	if createdID == "" || createdID == "profile-1" || createdID == "profile-2" {
		t.Fatalf("CREATE returned invalid profile id %q", createdID)
	}
	if replayedID := post(t, "profile-1", "create", create, writer, 200, true); replayedID != createdID {
		t.Fatalf("CREATE replay returned %q, want %q", replayedID, createdID)
	}
	created := read(t, createdID, writer)
	if created.Name != "Search Profile" {
		t.Fatalf("created profile name = %q, want trimmed name", created.Name)
	}
	assertSelection(t, e, createdID)
	var storedID, storedName, levelFrom, levelTo string
	if err := db.DB.QueryRow(`SELECT id,name,"levelFrom","levelTo" FROM "Profile" WHERE name='Search Profile'`).
		Scan(&storedID, &storedName, &levelFrom, &levelTo); err != nil {
		t.Fatal(err)
	}
	if storedID != createdID || storedName != "Search Profile" || levelFrom != "junior" || levelTo != "lead" {
		t.Fatalf("created profile fields: id=%q name=%q levels=%q..%q", storedID, storedName, levelFrom, levelTo)
	}

	renameBefore := read(t, "profile-1", writer)
	renameOne := map[string]any{
		"revision": renameBefore.Revision, "action": "RENAME", "name": "  Backend & Platform  ",
	}
	if got := post(t, "profile-1", "rename-one", renameOne, writer, 200, false); got != "profile-1" {
		t.Fatalf("RENAME returned %q, want profile-1", got)
	}
	afterRenameOne := read(t, "profile-1", writer)
	if afterRenameOne.Name != "Backend & Platform" {
		t.Fatalf("renamed name = %q, want trimmed name", afterRenameOne.Name)
	}
	renameTwo := map[string]any{
		"revision": afterRenameOne.Revision, "action": "RENAME", "name": "Final Backend",
	}
	if got := post(t, "profile-1", "rename-two", renameTwo, writer, 200, false); got != "profile-1" {
		t.Fatalf("second RENAME returned %q, want profile-1", got)
	}
	if got := post(t, "profile-1", "rename-one", renameOne, writer, 200, true); got != "profile-1" {
		t.Fatalf("delayed RENAME replay returned %q, want profile-1", got)
	}
	if got := read(t, "profile-1", writer); got.Name != "Final Backend" {
		t.Fatalf("delayed replay changed current profile name: %#v", got)
	}
	changedKeyBody := map[string]any{
		"revision": afterRenameOne.Revision, "action": "RENAME", "name": "Different request",
	}
	post(t, "profile-1", "rename-one", changedKeyBody, writer, 409, false)
	post(t, "profile-1", "stale-rename", map[string]any{
		"revision": afterRenameOne.Revision, "action": "RENAME", "name": "Stale name",
	}, writer, 409, false)

	// A delayed CREATE retry must also replay instead of creating a duplicate.
	if got := post(t, "profile-1", "create", create, writer, 200, true); got != createdID {
		t.Fatalf("delayed CREATE replay returned %q, want %q", got, createdID)
	}
	var createdCount int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "Profile" WHERE name='Search Profile'`).Scan(&createdCount); err != nil {
		t.Fatal(err)
	}
	if createdCount != 1 {
		t.Fatalf("delayed CREATE replay left %d profiles, want 1", createdCount)
	}
	assertSelection(t, e, createdID)
}

func assertSelection(t *testing.T, e *testAPI, want string) {
	t.Helper()
	var got string
	if err := e.database.DB.QueryRow(`SELECT value FROM "Setting" WHERE "key"='openProfileId'`).Scan(&got); err != nil || got != want {
		t.Fatalf("remembered profile %q, want %q: %v", got, want, err)
	}
}

func testProfileManagementDeletion(t *testing.T) {
	t.Helper()
	e := newTestAPI(t)
	db := e.database
	db.Exec(`DELETE FROM "Profile" WHERE id='first'`)
	const endpoint = "/api/mobile/v1/profiles/manage?profileId="
	const path = endpoint + "profile-1"
	writer := bearer(e.issueToken(t, false))
	reader := bearer(e.issueToken(t, true))
	e.server.config.ProfileManagement = true

	db.Exec(`INSERT INTO "AgentSearch" (id,"profileId",name,query,"updatedAt") VALUES
		('search-profile-1','profile-1','First search',`+db.JSONPlaceholder()+`,?),
		('search-profile-2','profile-2','Second search',`+db.JSONPlaceholder()+`,?)`,
		`{"keywords":"first"}`, db.Now, `{"keywords":"second"}`, db.Now)

	frozen := freezeProfileEntries(t, e)
	if !strings.Contains(frozen, "Product designer") {
		t.Fatal("frozen fixture does not contain the seeded profile headline")
	}
	db.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt")
		VALUES ('profile-management-document','app-sent','EMAIL',`+db.JSONPlaceholder()+`,?)`,
		`[{"id":"body","label":"Body","text":"Preserve this document"}]`, db.Now)

	read := func(t *testing.T, profileID string, headers map[string]string) profileManagementView {
		t.Helper()
		response := e.request(t, "GET", endpoint+profileID, nil, headers)
		if response.Code != 200 {
			t.Fatalf("GET %s: %d %s", profileID, response.Code, response.Body.String())
		}
		got := decodeBody[profileManagementView](t, response)
		if got.ProfileID != profileID || !validProfileManagementRevision(got.Revision) {
			t.Fatalf("invalid profile-management response: %#v", got)
		}
		return got
	}
	post := func(t *testing.T, profileID, key string, body any, headers map[string]string, want int, replay bool) string {
		t.Helper()
		requestHeaders := map[string]string{
			"Authorization":   headers["Authorization"],
			"Idempotency-Key": "profile-management-" + key,
		}
		response := e.request(t, "POST", endpoint+profileID, body, requestHeaders)
		gotReplay := response.Header().Get("Idempotency-Replayed") == "true"
		if response.Code != want || gotReplay != replay {
			t.Fatalf("%s: want %d replay=%t, got %d replay=%t body=%s",
				key, want, replay, response.Code, gotReplay, response.Body.String())
		}
		if want != 200 {
			return ""
		}
		return decodeBody[profileManagementResult](t, response).ProfileID
	}

	before := read(t, "profile-1", writer)
	if before.Applications != 2 || before.Searches != 1 || before.FallbackName != "Frontend" || !before.CanDelete {
		t.Fatalf("unexpected pre-delete details: %#v", before)
	}
	deleteBody := map[string]any{"revision": before.Revision, "action": "DELETE", "confirm": true}
	post(t, "profile-1", "delete-disabled", deleteBody, writer, 403, false)

	e.server.config.ProfileDeletion = true
	post(t, "profile-1", "readonly-delete", deleteBody, reader, 403, false)
	post(t, "profile-1", "delete-no-confirm", map[string]any{
		"revision": before.Revision, "action": "DELETE", "confirm": false,
	}, writer, 400, false)
	post(t, "profile-1", "ambiguous-confirm", `{"action":"DELETE","revision":"`+before.Revision+`","confirm":false,"confirm":true}`, writer, 400, false)

	db.Exec(`INSERT INTO "PostingScore" (source,"externalId","profileId",score,reasons,"redFlags","scoredWith","updatedAt")
		VALUES ('fixture','job','profile-1',70,'[]','[]','test',CURRENT_TIMESTAMP),
		       ('fixture','job','profile-2',80,'[]','[]','test',CURRENT_TIMESTAMP)`)
	db.Exec(`INSERT INTO "Startup" (id,source,"externalId",company,roles,emails,links,reasons,"profileId","updatedAt")
		VALUES ('startup','fixture','1','Studio','[]','[]','[]','[]','profile-1',CURRENT_TIMESTAMP)`)
	post(t, "profile-1", "stale-delete", deleteBody, writer, 409, false)
	current := read(t, "profile-1", writer)
	deleteBody = map[string]any{"revision": current.Revision, "action": "DELETE", "confirm": true}
	fallbackID := post(t, "profile-1", "delete-source", deleteBody, writer, 200, false)
	if fallbackID != "profile-2" {
		t.Fatalf("DELETE returned fallback profile %q, want profile-2", fallbackID)
	}

	assertSelection(t, e, "profile-2")
	var scores, startups int
	if err := db.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM "PostingScore" WHERE source='fixture'),
		(SELECT COUNT(*) FROM "Startup" WHERE id='startup' AND "profileId" IS NULL)`).Scan(&scores, &startups); err != nil || scores != 1 || startups != 1 {
		t.Fatalf("unexpected score count %d or detached startups %d: %v", scores, startups, err)
	}
	if got := read(t, "profile-2", writer); got.Applications != 0 || got.Searches != 2 || got.CanDelete {
		t.Fatalf("fallback profile after delete: %#v", got)
	}
	if response := e.request(t, "GET", path, nil, writer); response.Code != 404 {
		t.Fatalf("deleted profile still readable: %d %s", response.Code, response.Body.String())
	}
	var detachedApplications, movedSearches, remainingProfiles int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "Application" WHERE "profileId" IS NULL AND id IN ('app-other','app-sent')`).
		Scan(&detachedApplications); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "AgentSearch" WHERE "profileId"='profile-2'`).
		Scan(&movedSearches); err != nil {
		t.Fatal(err)
	}
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "Profile"`).Scan(&remainingProfiles); err != nil {
		t.Fatal(err)
	}
	if detachedApplications != 2 || movedSearches != 2 || remainingProfiles != 1 {
		t.Fatalf("delete reassignment: applications=%d searches=%d profiles=%d",
			detachedApplications, movedSearches, remainingProfiles)
	}
	var documentID, applicationID, kind, units string
	if err := db.DB.QueryRow(`SELECT id,"applicationId",kind,CAST(units AS TEXT) FROM "Document"
		WHERE id='profile-management-document'`).Scan(&documentID, &applicationID, &kind, &units); err != nil {
		t.Fatalf("read preserved document: %v", err)
	}
	if documentID != "profile-management-document" || applicationID != "app-sent" ||
		kind != "EMAIL" || !strings.Contains(units, "Preserve this document") {
		t.Fatalf("document changed during profile deletion: %q %q %q %q", documentID, applicationID, kind, units)
	}
	if got := frozenProfileEntries(t, e); got != frozen {
		t.Fatal("deleting a profile rewrote a frozen sent snapshot")
	}

	last := read(t, "profile-2", writer)
	post(t, "profile-2", "delete-last", map[string]any{
		"revision": last.Revision, "action": "DELETE", "confirm": true,
	}, writer, 409, false)

	// Replaying the successful delete remains safe even though its source is gone.
	if got := post(t, "profile-1", "delete-source", deleteBody, writer, 200, true); got != "profile-2" {
		t.Fatalf("deleted-source replay returned %q, want profile-2", got)
	}
	if final := read(t, "profile-2", writer); final.Applications != 0 || final.Searches != 2 || final.CanDelete {
		t.Fatalf("delete replay changed fallback profile: %#v", final)
	}
}

func validProfileManagementRevision(revision string) bool {
	return len(revision) == 64 && strings.Trim(revision, "0123456789abcdef") == ""
}
