//go:build integration

package api

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestResumeEntries(t *testing.T) {
	for _, section := range []string{"certifications", "publications"} {
		t.Run(section, func(t *testing.T) {
			testResumeEntrySection(t, section)
		})
	}
}

func testResumeEntrySection(t *testing.T, section string) {
	t.Helper()
	e := newTestAPI(t)
	writeHeaders := bearer(e.issueToken(t, false))
	readHeaders := bearer(e.issueToken(t, true))
	seedResumeEntries(t, e, section)
	frozen := freezeProfileEntries(t, e)
	if !strings.Contains(frozen, "Original") {
		t.Fatal("frozen sent snapshot does not contain the seeded resume entry")
	}

	otherSection := "publications"
	if section == "publications" {
		otherSection = "certifications"
	}
	if response := e.request(t, "GET", profileEntriesPath(section, "profile-1"), nil, writeHeaders); response.Code != 404 {
		t.Fatalf("%s must default off: %d %s", section, response.Code, response.Body.String())
	}
	if response := e.request(t, "GET", profileEntriesPath(otherSection, "profile-1"), nil, writeHeaders); response.Code != 404 {
		t.Fatalf("%s flag must remain independent: %d %s", otherSection, response.Code, response.Body.String())
	}
	setResumeEntryFlag(e, section, true)
	if response := e.request(t, "GET", profileEntriesPath(section, "profile-1"), nil, readHeaders); response.Code != 200 {
		t.Fatalf("read-only GET %s: %d %s", section, response.Code, response.Body.String())
	}
	if response := e.request(t, "GET", profileEntriesPath(otherSection, "profile-1"), nil, writeHeaders); response.Code != 404 {
		t.Fatalf("enabling %s exposed %s: %d %s", section, otherSection, response.Code, response.Body.String())
	}
	profileEntryPost(t, e, otherSection, "profile-1", writeHeaders, "disabled-create", map[string]any{"action": "CREATE"}, 404, false)
	profileEntryPost(t, e, section, "profile-1", readHeaders, "readonly-create", map[string]any{"action": "CREATE"}, 403, false)

	wantIDs := seededResumeEntryIDs(section)
	foreignCursor := profileEntriesPath(section, "profile-1") + "&after=" + resumeEntryID(section, 99)
	if res := e.request(t, "GET", foreignCursor, nil, writeHeaders); res.Code != 409 {
		t.Fatalf("foreign cursor: HTTP %d", res.Code)
	}
	first := readProfileEntryPage(t, e, section, "profile-1", writeHeaders, "")
	if first.ProfileID != "profile-1" || len(first.Items) != 25 || first.NextCursor == nil {
		t.Fatalf("first page = profile %q, items %d, cursor %v", first.ProfileID, len(first.Items), first.NextCursor)
	}
	if *first.NextCursor != wantIDs[24] {
		t.Fatalf("first page cursor = %q, want last ID %q", *first.NextCursor, wantIDs[24])
	}
	for i, item := range first.Items {
		assertResumeEntryShape(t, section, item)
		if item["id"] != wantIDs[i] {
			t.Fatalf("first page item %d = %v, want %q", i, item["id"], wantIDs[i])
		}
	}
	second := readProfileEntryPage(t, e, section, "profile-1", writeHeaders, *first.NextCursor)
	if len(second.Items) != 2 || second.Items[0]["id"] != wantIDs[25] || second.Items[1]["id"] != wantIDs[26] {
		t.Fatalf("second page items = %#v", second.Items)
	}
	foreignPage := readProfileEntryPage(t, e, section, "profile-2", writeHeaders, "")
	if len(foreignPage.Items) != 1 || foreignPage.Items[0]["id"] != resumeEntryID(section, 99) {
		t.Fatalf("profile isolation page = %#v", foreignPage.Items)
	}

	// REORDER requires the complete observed list and complete desired list.
	reorderedIDs := append([]string(nil), wantIDs...)
	for left, right := 0, len(reorderedIDs)-1; left < right; left, right = left+1, right-1 {
		reorderedIDs[left], reorderedIDs[right] = reorderedIDs[right], reorderedIDs[left]
	}
	reorder := map[string]any{"action": "REORDER", "previousIds": wantIDs, "ids": reorderedIDs}
	profileEntryPost(t, e, section, "profile-1", readHeaders, "readonly-reorder", reorder, 403, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "reorder", reorder, 204, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "reorder", reorder, 204, true)

	currentIDs := readAllResumeEntryIDs(t, e, section, "profile-1", writeHeaders)
	assertResumeEntryIDs(t, currentIDs, reorderedIDs)
	reorderedFirst := readProfileEntryPage(t, e, section, "profile-1", writeHeaders, "")
	if len(reorderedFirst.Items) != 25 || reorderedFirst.NextCursor == nil || *reorderedFirst.NextCursor != reorderedIDs[24] {
		t.Fatalf("reordered first page = %d items, cursor %v", len(reorderedFirst.Items), reorderedFirst.NextCursor)
	}
	reorderedSecond := readProfileEntryPage(t, e, section, "profile-1", writeHeaders, *reorderedFirst.NextCursor)
	if len(reorderedSecond.Items) != 2 || reorderedSecond.Items[0]["id"] != reorderedIDs[25] || reorderedSecond.Items[1]["id"] != reorderedIDs[26] {
		t.Fatalf("reordered second page items = %#v", reorderedSecond.Items)
	}
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "order-stale", map[string]any{
		"action": "REORDER", "previousIds": wantIDs, "ids": wantIDs,
	}, 409, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "order-incomplete-observed", map[string]any{
		"action": "REORDER", "previousIds": reorderedIDs[:len(reorderedIDs)-1], "ids": reorderedIDs,
	}, 409, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "order-incomplete-desired", map[string]any{
		"action": "REORDER", "previousIds": reorderedIDs, "ids": reorderedIDs[:len(reorderedIDs)-1],
	}, 409, false)
	foreignOrder := append([]string(nil), reorderedIDs...)
	foreignOrder[len(foreignOrder)-1] = resumeEntryID(section, 99)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "order-foreign", map[string]any{
		"action": "REORDER", "previousIds": reorderedIDs, "ids": foreignOrder,
	}, 409, false)
	duplicateOrder := append([]string(nil), reorderedIDs...)
	duplicateOrder[len(duplicateOrder)-1] = duplicateOrder[0]
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "order-duplicate", map[string]any{
		"action": "REORDER", "previousIds": reorderedIDs, "ids": duplicateOrder,
	}, 409, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "order-malformed", map[string]any{
		"action": "REORDER", "previousIds": reorderedIDs, "ids": "not-an-id-array",
	}, 400, false)
	assertResumeEntryIDs(t, readAllResumeEntryIDs(t, e, section, "profile-1", writeHeaders), reorderedIDs)

	create := map[string]any{"action": "CREATE"}
	createdID := profileEntryPost(t, e, section, "profile-1", writeHeaders, "create", create, 200, false)
	if createdID == "" {
		t.Fatal("CREATE returned an empty id")
	}
	if replayedID := profileEntryPost(t, e, section, "profile-1", writeHeaders, "create", create, 200, true); replayedID != createdID {
		t.Fatalf("CREATE replay returned %q, want %q", replayedID, createdID)
	}
	created := findProfileEntry(t, e, section, "profile-1", writeHeaders, createdID)
	assertResumeEntryShape(t, section, created)
	assertResumeEntryDefaults(t, section, created)
	// A delayed exact retry cannot reorder a list that has since grown.
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "reorder", reorder, 204, true)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "old-membership", reorder, 409, false)
	if got := readAllResumeEntryIDs(t, e, section, "profile-1", writeHeaders)[0]; got != createdID {
		t.Fatalf("CREATE position = %q, want head %q", got, createdID)
	}

	entryID := resumeEntryID(section, 0)
	initial := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID)
	assertResumeEntryShape(t, section, initial)
	if section == "certifications" {
		if initial["name"] != "Original certification" || initial["issuer"] != "Original issuer" ||
			initial["credentialId"] != "credential-000" || initial["year"] != float64(2022) ||
			initial["month"] != float64(6) || initial["expiryYear"] != float64(2028) || initial["expiryMonth"] != nil {
			t.Fatalf("initial certification fields = %#v", initial)
		}
	} else if initial["citation"] != "Original publication" || initial["link"] != "https://example.test/original" || initial["onResumes"] != true {
		t.Fatalf("initial publication fields = %#v", initial)
	}

	incomplete := copyProfileEntry(initial)
	if section == "certifications" {
		for _, field := range []string{"year", "month", "expiryYear", "expiryMonth"} {
			delete(incomplete, field)
		}
	} else {
		delete(incomplete, "link")
	}
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "save-incomplete", map[string]any{
		"action": "SAVE", "entry": incomplete,
	}, 400, false)

	updated := copyProfileEntry(initial)
	if section == "certifications" {
		updated["name"] = "Updated certification"
		updated["issuer"] = "Updated issuer"
		updated["credentialId"] = "credential-updated"
		updated["year"], updated["month"] = nil, nil
		updated["expiryYear"], updated["expiryMonth"] = nil, nil
	} else {
		updated["citation"] = "Updated publication"
	}
	updated["link"] = "https://example.test/updated"
	updated["onResumes"] = false
	save := map[string]any{"action": "SAVE", "entry": updated}
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "save", save, 204, false)
	saved := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID)
	if saved["revision"] == initial["revision"] {
		t.Fatal("SAVE did not issue a fresh revision")
	}
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "save", save, 204, true)
	if replayedSave := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID); !reflect.DeepEqual(saved, replayedSave) {
		t.Fatal("exact SAVE replay changed the stored entry")
	}
	if saved["link"] != updated["link"] || saved["onResumes"] != false {
		t.Fatalf("saved common fields = %#v", saved)
	}
	updated["revision"] = saved["revision"]
	if !reflect.DeepEqual(updated, saved) {
		t.Fatal("save changed submitted fields")
	}
	altered := copyProfileEntry(saved)
	altered["onResumes"] = true
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-changed", map[string]any{
		"action": "REMOVE", "entry": altered,
	}, 409, false)
	altered["link"] = strings.Repeat("x", 501)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "invalid-link", map[string]any{
		"action": "SAVE", "entry": altered,
	}, 400, false)
	if section == "certifications" {
		for _, field := range []string{"year", "month", "expiryYear", "expiryMonth"} {
			if value, exists := saved[field]; !exists || value != nil {
				t.Fatalf("explicitly cleared %s = %#v, want null", field, value)
			}
		}
		badDate := copyProfileEntry(saved)
		badDate["month"] = 13
		profileEntryPost(t, e, section, "profile-1", writeHeaders, "save-invalid-month", map[string]any{
			"action": "SAVE", "entry": badDate,
		}, 400, false)
	} else if saved["citation"] != "Updated publication" {
		t.Fatalf("saved publication fields = %#v", saved)
	}
	badBoolean := copyProfileEntry(saved)
	badBoolean["onResumes"] = "no"
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "save-invalid-boolean", map[string]any{
		"action": "SAVE", "entry": badBoolean,
	}, 400, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "save-stale-revision", map[string]any{
		"action": "SAVE", "entry": initial,
	}, 409, false)
	profileEntryPost(t, e, section, "profile-2", writeHeaders, "save-wrong-profile", map[string]any{
		"action": "SAVE", "entry": saved,
	}, 409, false)
	if latest := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID); !reflect.DeepEqual(saved, latest) {
		t.Fatal("rejected SAVE changed the stored entry")
	}

	removedEntry := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID)
	remove := map[string]any{"action": "REMOVE", "entry": removedEntry}
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-restore", remove, 204, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-restore", remove, 204, true)
	if _, found := findProfileEntryIfPresent(t, e, section, "profile-1", writeHeaders, entryID); found {
		t.Fatal("REMOVE retained the entry")
	}
	restore := map[string]any{"action": "RESTORE", "entry": removedEntry}
	otherToken := bearer(e.issueToken(t, false))
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "restore-new-key", restore, 409, false)
	profileEntryPost(t, e, section, "profile-1", otherToken, "remove-restore", restore, 409, false)
	profileEntryPost(t, e, section, "profile-2", writeHeaders, "remove-restore", restore, 409, false)
	tampered := copyProfileEntry(removedEntry)
	if section == "certifications" {
		tampered["name"] = "Tampered"
	} else {
		tampered["citation"] = "Tampered"
	}
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-restore", map[string]any{
		"action": "RESTORE", "entry": tampered,
	}, 409, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-restore", restore, 204, false)
	profileEntryPost(t, e, section, "profile-1", writeHeaders, "remove-restore", restore, 204, true)
	restored := findProfileEntry(t, e, section, "profile-1", writeHeaders, entryID)
	if restored["revision"] == removedEntry["revision"] {
		t.Fatal("RESTORE did not issue a fresh revision")
	}
	saved["revision"] = restored["revision"]
	if !reflect.DeepEqual(saved, restored) {
		t.Fatal("restore changed saved fields")
	}
	restoredIDs := readAllResumeEntryIDs(t, e, section, "profile-1", writeHeaders)
	if restoredIDs[len(restoredIDs)-1] != entryID {
		t.Fatalf("RESTORE position = %q, want append %q", restoredIDs[len(restoredIDs)-1], entryID)
	}
	if got := frozenProfileEntries(t, e); got != frozen {
		t.Fatal("editing resume entries rewrote a frozen sent snapshot")
	}
}

func seedResumeEntries(t *testing.T, e *testAPI, section string) {
	t.Helper()
	for i := 0; i < 27; i++ {
		insertResumeEntry(e, section, "profile-1", i, i%3)
	}
	insertResumeEntry(e, section, "profile-2", 99, 0)
}

func insertResumeEntry(e *testAPI, section, profileID string, index, sort int) {
	id := resumeEntryID(section, index)
	if section == "certifications" {
		name, issuer, credentialID, link := fmt.Sprintf("Certification %02d", index), "Issuer", "credential-"+fmt.Sprintf("%03d", index), ""
		var year, month, expiryYear, expiryMonth any
		if index == 0 {
			name, issuer, credentialID, link = "Original certification", "Original issuer", "credential-000", "https://example.test/original"
			year, month, expiryYear = 2022, 6, 2028
		} else if index == 99 {
			name, issuer = "Foreign certification", "Other issuer"
		}
		e.database.Exec(`INSERT INTO "Certification" (
			id,"profileId",name,issuer,year,month,"expiryYear","expiryMonth","credentialId",link,"onResumes",sort,"updatedAt"
		) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,CURRENT_TIMESTAMP)`,
			id, profileID, name, issuer, year, month, expiryYear, expiryMonth, credentialID, link, true, sort)
		return
	}
	citation, link := fmt.Sprintf("Publication %02d", index), ""
	if index == 0 {
		citation, link = "Original publication", "https://example.test/original"
	} else if index == 99 {
		citation = "Foreign publication"
	}
	e.database.Exec(`INSERT INTO "Publication" (id,"profileId",citation,link,"onResumes",sort,"updatedAt")
		VALUES (?,?,?,?,?,?,CURRENT_TIMESTAMP)`, id, profileID, citation, link, true, sort)
}

func setResumeEntryFlag(e *testAPI, section string, enabled bool) {
	switch section {
	case "certifications":
		e.server.config.ProfileCertifications = enabled
	case "publications":
		e.server.config.ProfilePublications = enabled
	}
}

func resumeEntryID(section string, index int) string {
	prefix := "certification"
	if section == "publications" {
		prefix = "publication"
	}
	return fmt.Sprintf("%s-%03d", prefix, index)
}

func seededResumeEntryIDs(section string) []string {
	ids := make([]string, 0, 27)
	for sort := 0; sort < 3; sort++ {
		for i := 0; i < 27; i++ {
			if i%3 == sort {
				ids = append(ids, resumeEntryID(section, i))
			}
		}
	}
	return ids
}

func readAllResumeEntryIDs(t *testing.T, e *testAPI, section, profileID string, headers map[string]string) []string {
	t.Helper()
	var ids []string
	cursor := ""
	for pageNumber := 0; pageNumber < 100; pageNumber++ {
		page := readProfileEntryPage(t, e, section, profileID, headers, cursor)
		for _, item := range page.Items {
			id, ok := item["id"].(string)
			if !ok {
				t.Fatalf("%s entry id has type %T", section, item["id"])
			}
			ids = append(ids, id)
		}
		if page.NextCursor == nil || *page.NextCursor == "" {
			return ids
		}
		if *page.NextCursor == cursor {
			t.Fatalf("%s cursor did not advance: %q", section, cursor)
		}
		cursor = *page.NextCursor
	}
	t.Fatalf("%s pagination exceeded guard", section)
	return nil
}

func assertResumeEntryIDs(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("resume entry IDs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("resume entry ID %d = %q, want %q", i, got[i], want[i])
		}
	}
}

func assertResumeEntryShape(t *testing.T, section string, entry map[string]any) {
	t.Helper()
	fields := []string{"id", "revision", "onResumes", "link"}
	if section == "certifications" {
		fields = append(fields, "name", "issuer", "credentialId", "year", "month", "expiryYear", "expiryMonth")
	} else {
		fields = append(fields, "citation")
	}
	for _, field := range fields {
		if _, exists := entry[field]; !exists {
			t.Fatalf("%s entry is missing %q: %#v", section, field, entry)
		}
	}
	if revision, ok := entry["revision"].(string); !ok || revision == "" {
		t.Fatalf("%s entry revision = %#v", section, entry["revision"])
	}
	if _, exists := entry["sort"]; exists {
		t.Fatalf("%s entry unexpectedly exposes sort: %#v", section, entry)
	}
}

func assertResumeEntryDefaults(t *testing.T, section string, entry map[string]any) {
	t.Helper()
	if entry["onResumes"] != true || entry["link"] != "" {
		t.Fatalf("%s CREATE defaults = %#v", section, entry)
	}
	if section == "certifications" {
		if entry["name"] != "" || entry["issuer"] != "" || entry["credentialId"] != "" {
			t.Fatalf("certification CREATE text defaults = %#v", entry)
		}
		for _, field := range []string{"year", "month", "expiryYear", "expiryMonth"} {
			if value, exists := entry[field]; !exists || value != nil {
				t.Fatalf("certification CREATE %s = %#v, want null", field, value)
			}
		}
	} else if entry["citation"] != "" {
		t.Fatalf("publication CREATE default = %#v", entry["citation"])
	}
}
