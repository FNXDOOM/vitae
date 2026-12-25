//go:build integration

package api

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestProfileReferences(t *testing.T) {
	e := newTestAPI(t)
	writeHeaders := bearer(e.issueToken(t, false))
	readHeaders := bearer(e.issueToken(t, true))
	seedProfileReference(t, e)
	frozen := freezeProfileEntries(t, e)
	if !strings.Contains(frozen, "private@example.test") {
		t.Fatal("the sent snapshot must contain the original contact for this test")
	}

	path := profileEntriesPath("references", "profile-1")
	if response := e.request(t, "GET", path, nil, writeHeaders); response.Code != 404 {
		t.Fatalf("references must default off: %d %s", response.Code, response.Body.String())
	}
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "disabled-create",
		map[string]any{"action": "CREATE"}, 404, false)

	e.server.config.ProfileReferences = true
	if response := e.request(t, "GET", path, nil, readHeaders); response.Code != 200 {
		t.Fatalf("read-only GET: %d %s", response.Code, response.Body.String())
	}
	profileEntryPost(t, e, "references", "profile-1", readHeaders, "readonly-create",
		map[string]any{"action": "CREATE"}, 403, false)
	if response := e.request(t, "GET", profileEntriesPath("references", "missing-profile"), nil, writeHeaders); response.Code != 404 {
		t.Fatalf("missing profile GET: %d %s", response.Code, response.Body.String())
	}

	if response := e.request(t, "POST", path, map[string]any{"action": "CREATE"}, bearer(e.issueToken(t, false))); response.Code != 400 {
		t.Fatalf("missing Idempotency-Key: %d %s", response.Code, response.Body.String())
	}

	initialPage := readProfileEntryPage(t, e, "references", "profile-1", writeHeaders, "")
	if initialPage.ProfileID != "profile-1" || len(initialPage.Items) != 1 {
		t.Fatalf("initial references page = %#v", initialPage)
	}
	initial := initialPage.Items[0]
	assertReferenceShape(t, initial)
	if initial["id"] != "reference-1" || initial["name"] != "Original Reference" ||
		initial["relation"] != "Mentor" || initial["company"] != "Example Co" ||
		initial["email"] != "private@example.test" || initial["phone"] != "+1 555 0100" {
		t.Fatalf("seeded reference = %#v", initial)
	}

	create := map[string]any{"action": "CREATE"}
	createdID := profileEntryPost(t, e, "references", "profile-1", writeHeaders, "create",
		create, 200, false)
	if createdID == "" {
		t.Fatal("CREATE returned an empty id")
	}
	if replayedID := profileEntryPost(t, e, "references", "profile-1", writeHeaders, "create",
		create, 200, true); replayedID != createdID {
		t.Fatalf("CREATE replay returned %q, want %q", replayedID, createdID)
	}
	created := findReference(t, e, "profile-1", writeHeaders, createdID)
	assertReferenceShape(t, created)
	assertReferenceBlank(t, created)

	blankSave := map[string]any{"action": "SAVE", "entry": created}
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "save-blank",
		blankSave, 204, false)
	blankSaved := findReference(t, e, "profile-1", writeHeaders, createdID)
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "save-blank",
		blankSave, 204, true)
	if replayed := findReference(t, e, "profile-1", writeHeaders, createdID); !reflect.DeepEqual(blankSaved, replayed) {
		t.Fatal("exact blank SAVE replay changed the reference")
	}

	boundary := copyReference(blankSaved)
	boundary["name"] = strings.Repeat("n", 200)
	boundary["relation"] = strings.Repeat("r", 200)
	boundary["company"] = strings.Repeat("c", 200)
	boundary["email"] = strings.Repeat("e", 320)
	boundary["phone"] = strings.Repeat("p", 60)
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "save-boundaries",
		map[string]any{"action": "SAVE", "entry": boundary}, 204, false)
	boundarySaved := findReference(t, e, "profile-1", writeHeaders, createdID)
	for _, field := range []string{"name", "relation", "company", "email", "phone"} {
		if boundarySaved[field] != boundary[field] {
			t.Fatalf("boundary %s = %#v, want %#v", field, boundarySaved[field], boundary[field])
		}
	}
	for _, invalid := range []struct {
		name  string
		field string
		value string
	}{
		{"long-name", "name", strings.Repeat("n", 201)},
		{"long-relation", "relation", strings.Repeat("r", 201)},
		{"long-company", "company", strings.Repeat("c", 201)},
		{"long-email", "email", strings.Repeat("e", 321)},
		{"long-phone", "phone", strings.Repeat("p", 61)},
	} {
		entry := copyReference(boundarySaved)
		entry[invalid.field] = invalid.value
		profileEntryPost(t, e, "references", "profile-1", writeHeaders, invalid.name,
			map[string]any{"action": "SAVE", "entry": entry}, 400, false)
	}

	edited := copyReference(initial)
	edited["name"] = "Updated Reference"
	edited["relation"] = "Former manager"
	edited["company"] = "Updated Co"
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "save-private-contact",
		map[string]any{"action": "SAVE", "entry": edited}, 204, false)
	saved := findReference(t, e, "profile-1", writeHeaders, "reference-1")
	assertReferenceShape(t, saved)
	if saved["revision"] == initial["revision"] || saved["name"] != edited["name"] ||
		saved["relation"] != edited["relation"] || saved["company"] != edited["company"] ||
		saved["email"] != initial["email"] || saved["phone"] != initial["phone"] {
		t.Fatalf("SAVE did not preserve private contact fields: %#v", saved)
	}
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "save-private-contact",
		map[string]any{"action": "SAVE", "entry": edited}, 204, true)
	if replayed := findReference(t, e, "profile-1", writeHeaders, "reference-1"); !reflect.DeepEqual(saved, replayed) {
		t.Fatal("exact SAVE replay changed the reference")
	}

	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "stale-save",
		map[string]any{"action": "SAVE", "entry": initial}, 409, false)
	incomplete := copyReference(saved)
	delete(incomplete, "phone")
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "incomplete-save",
		map[string]any{"action": "SAVE", "entry": incomplete}, 400, false)
	withResumeFlag := copyReference(saved)
	withResumeFlag["onResumes"] = true
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "unsupported-on-resumes",
		map[string]any{"action": "SAVE", "entry": withResumeFlag}, 400, false)
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "unsupported-reorder",
		map[string]any{"action": "REORDER", "previousIds": []string{"reference-1", createdID}, "ids": []string{createdID, "reference-1"}}, 400, false)
	nullContact := copyReference(saved)
	nullContact["email"] = nil
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "null-email",
		map[string]any{"action": "SAVE", "entry": nullContact}, 400, false)
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "save-private-contact",
		map[string]any{"action": "SAVE", "entry": saved}, 409, false)
	profileEntryPost(t, e, "references", "profile-2", writeHeaders, "wrong-profile-save",
		map[string]any{"action": "SAVE", "entry": saved}, 409, false)

	altered := copyReference(saved)
	altered["email"] = "changed@example.test"
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "altered-remove",
		map[string]any{"action": "REMOVE", "entry": altered}, 409, false)

	remove := map[string]any{"action": "REMOVE", "entry": saved}
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "remove-restore",
		remove, 204, false)
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "remove-restore",
		remove, 204, true)
	if _, found := findProfileEntryIfPresent(t, e, "references", "profile-1", writeHeaders, "reference-1"); found {
		t.Fatal("REMOVE retained the reference")
	}

	restore := map[string]any{"action": "RESTORE", "entry": saved}
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "new-restore-key",
		restore, 409, false)
	profileEntryPost(t, e, "references", "profile-1", bearer(e.issueToken(t, false)), "remove-restore",
		restore, 409, false)
	profileEntryPost(t, e, "references", "profile-2", writeHeaders, "remove-restore",
		restore, 409, false)
	tampered := copyReference(saved)
	tampered["name"] = "Tampered"
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "remove-restore",
		map[string]any{"action": "RESTORE", "entry": tampered}, 409, false)
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "remove-restore",
		restore, 204, false)
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "remove-restore",
		restore, 204, true)
	// A delayed reply to the original removal must not delete the restored contact.
	profileEntryPost(t, e, "references", "profile-1", writeHeaders, "remove-restore",
		remove, 204, true)
	restored := findReference(t, e, "profile-1", writeHeaders, "reference-1")
	expected := copyReference(saved)
	expected["revision"] = restored["revision"]
	if restored["revision"] == saved["revision"] || !reflect.DeepEqual(restored, expected) {
		t.Fatal("RESTORE changed the contact or reused the old revision")
	}
	restoredPage := readProfileEntryPage(t, e, "references", "profile-1", writeHeaders, "")
	if len(restoredPage.Items) != 2 || restoredPage.Items[0]["id"] != createdID ||
		restoredPage.Items[1]["id"] != "reference-1" {
		t.Fatalf("RESTORE did not append the reference: %#v", restoredPage.Items)
	}

	if got := frozenProfileEntries(t, e); got != frozen {
		t.Fatal("editing references rewrote a frozen sent snapshot")
	}
}

func seedProfileReference(t *testing.T, e *testAPI) {
	t.Helper()
	updatedAt := e.database.Now.Add(-time.Hour)
	e.database.Exec(`INSERT INTO "Reference" (
		id,"profileId",name,relation,company,email,phone,sort,"createdAt","updatedAt"
	) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		"reference-1", "profile-1", "Original Reference", "Mentor", "Example Co",
		"private@example.test", "+1 555 0100", 0, updatedAt, updatedAt)
}

func findReference(t *testing.T, e *testAPI, profileID string, headers map[string]string, id string) map[string]any {
	t.Helper()
	return findProfileEntry(t, e, "references", profileID, headers, id)
}

func assertReferenceShape(t *testing.T, entry map[string]any) {
	t.Helper()
	fields := []string{"id", "revision", "name", "relation", "company", "email", "phone"}
	if len(entry) != len(fields) {
		t.Fatalf("reference fields = %#v, want exactly %v", entry, fields)
	}
	for _, field := range fields {
		if _, ok := entry[field]; !ok {
			t.Fatalf("reference is missing %q: %#v", field, entry)
		}
	}
	revision, ok := entry["revision"].(string)
	if !ok {
		t.Fatalf("reference revision has type %T", entry["revision"])
	}
	parsed, err := time.Parse(time.RFC3339Nano, revision)
	if err != nil {
		t.Fatalf("invalid reference revision %q: %v", revision, err)
	}
	_, offset := parsed.Zone()
	if offset != 0 {
		t.Fatalf("reference revision %q is not UTC", revision)
	}
	for _, field := range []string{"id", "name", "relation", "company", "email", "phone"} {
		if _, ok := entry[field].(string); !ok {
			t.Fatalf("reference %s has type %T", field, entry[field])
		}
	}
}

func assertReferenceBlank(t *testing.T, entry map[string]any) {
	t.Helper()
	for _, field := range []string{"name", "relation", "company", "email", "phone"} {
		if entry[field] != "" {
			t.Fatalf("new reference %s = %#v, want blank", field, entry[field])
		}
	}
}

func copyReference(entry map[string]any) map[string]any {
	copy := make(map[string]any, len(entry))
	for key, value := range entry {
		copy[key] = value
	}
	return copy
}
