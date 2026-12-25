//go:build integration

package api

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestCustomSections(t *testing.T) {
	e := newTestAPI(t)
	writeHeaders := bearer(e.issueToken(t, false))
	readHeaders := bearer(e.issueToken(t, true))
	seedCustomSections(t, e)

	frozen := freezeProfileEntries(t, e)
	for _, text := range []string{"Original custom section", "Original custom item", "Original item details"} {
		if !strings.Contains(frozen, text) {
			t.Fatalf("frozen profile is missing %q", text)
		}
	}

	path := customSectionsPath("profile-1", "")
	if response := e.request(t, "GET", path, nil, writeHeaders); response.Code != 404 {
		t.Fatalf("custom sections must default off: %d %s", response.Code, response.Body.String())
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "disabled-create", map[string]any{
		"action": "CREATE", "title": "Disabled", "format": "LINES", "countsAs": "EXTRA_ACTIVITIES",
	}, 404, false)

	e.server.config.ProfileCustomSections = true
	sections := readCustomSections(t, e, "profile-1", readHeaders)
	if len(sections) != 1 || sections[0]["id"] != "custom-section-original" {
		t.Fatalf("initial sections = %#v", sections)
	}
	assertCustomSectionSummaryShape(t, sections[0])

	section := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	assertCustomSectionShape(t, section)
	initialRevision := customSectionRevision(t, section)
	originalItem := findCustomSectionItem(t, section, "custom-item-original")
	assertCustomItemShape(t, originalItem)
	if originalItem["title"] != "Original custom item" || originalItem["details"] != "Original item details" ||
		originalItem["startYear"] != float64(2020) || originalItem["startMonth"] != float64(4) ||
		originalItem["endYear"] != nil || originalItem["endMonth"] != nil {
		t.Fatalf("seeded item = %#v", originalItem)
	}

	foreignSection := readCustomSection(t, e, "profile-2", "custom-section-foreign", writeHeaders)
	foreignItemID := findCustomSectionItem(t, foreignSection, "custom-item-foreign")["id"].(string)
	if response := e.request(t, "GET", customSectionsPath("profile-1", "custom-section-foreign"), nil, writeHeaders); response.Code != 404 {
		t.Fatalf("foreign section detail: %d %s", response.Code, response.Body.String())
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "foreign-section-command", map[string]any{
		"action": "CREATE_ITEM", "sectionId": "custom-section-foreign",
		"revision": customSectionRevision(t, foreignSection), "title": "No access",
	}, 404, false)
	profileEntryPost(t, e, "custom-sections", "profile-1", readHeaders, "readonly-save", map[string]any{
		"action": "SAVE", "sectionId": "custom-section-original", "revision": initialRevision,
		"title": "Read-only edit", "countsAs": "EXTRA_ACTIVITIES",
	}, 403, false)

	create := map[string]any{
		"action": "CREATE", "title": "New custom section", "format": "LINES", "countsAs": "EXTRA_ACTIVITIES",
	}
	createdSectionID := profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "create-section", create, 200, false)
	if createdSectionID == "" {
		t.Fatal("CREATE returned an empty section id")
	}
	if replayedID := profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "create-section", create, 200, true); replayedID != createdSectionID {
		t.Fatalf("CREATE replay returned %q, want %q", replayedID, createdSectionID)
	}
	createdSection := readCustomSection(t, e, "profile-1", createdSectionID, writeHeaders)
	assertCustomSectionShape(t, createdSection)
	if createdSection["title"] != "New custom section" || createdSection["format"] != "LINES" ||
		createdSection["countsAs"] != "EXTRA_ACTIVITIES" || len(customSectionItems(t, createdSection)) != 0 {
		t.Fatalf("created section = %#v", createdSection)
	}
	// The test clock is fixed. Even an immediate Undo must invalidate edits
	// that were opened before the removal.
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "instant", map[string]any{
		"action": "REMOVE", "section": createdSection,
	}, 204, false)
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "instant", map[string]any{
		"action": "RESTORE", "section": createdSection,
	}, 204, false)
	if readCustomSection(t, e, "profile-1", createdSectionID, writeHeaders)["revision"] == createdSection["revision"] {
		t.Error("immediate section Undo reused the removed revision")
	}
	for _, invalid := range []struct {
		name string
		body map[string]any
	}{
		{"format", map[string]any{"action": "CREATE", "title": "Invalid", "format": "UNKNOWN", "countsAs": "EDUCATION"}},
		{"counts-as", map[string]any{"action": "CREATE", "title": "Invalid", "format": "ENTRIES", "countsAs": "UNKNOWN"}},
		{"profile-in-body", map[string]any{"action": "CREATE", "profileId": "profile-1", "title": "Invalid", "format": "ENTRIES", "countsAs": "EDUCATION"}},
	} {
		profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "invalid-create-"+invalid.name, invalid.body, 400, false)
	}
	sections = readCustomSections(t, e, "profile-1", writeHeaders)
	if len(sections) != 2 {
		t.Fatalf("sections after CREATE = %#v", sections)
	}

	saveSection := map[string]any{
		"action": "SAVE", "sectionId": "custom-section-original", "revision": initialRevision,
		"title": "Updated custom section", "countsAs": "EDUCATION",
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "save-section", saveSection, 204, false)
	savedSection := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	savedRevision := customSectionRevision(t, savedSection)
	if savedRevision == initialRevision || savedSection["title"] != "Updated custom section" || savedSection["countsAs"] != "EDUCATION" {
		t.Fatalf("SAVE section did not update aggregate: %#v", savedSection)
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "save-section", saveSection, 204, true)
	if replayed := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders); !reflect.DeepEqual(savedSection, replayed) {
		t.Fatal("exact SAVE replay changed the section")
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "stale-section-save", saveSection, 409, false)
	profileEntryPost(t, e, "custom-sections", "profile-2", writeHeaders, "wrong-profile-save", map[string]any{
		"action": "SAVE", "sectionId": "custom-section-original", "revision": savedRevision,
		"title": "Wrong profile", "countsAs": "EDUCATION",
	}, 404, false)
	formatChange := map[string]any{
		"action": "SAVE", "sectionId": "custom-section-original", "revision": savedRevision,
		"title": "Unsupported format change", "format": "LINES", "countsAs": "EDUCATION",
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "unsupported-format-save", formatChange, 400, false)
	if afterRejected := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders); !reflect.DeepEqual(savedSection, afterRejected) {
		t.Fatal("rejected section edits changed the aggregate")
	}

	createItem := map[string]any{
		"action": "CREATE_ITEM", "sectionId": "custom-section-original",
		"revision": savedRevision, "title": "New custom item",
	}
	createdItemID := profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "create-item", createItem, 200, false)
	if createdItemID == "" {
		t.Fatal("CREATE_ITEM returned an empty item id")
	}
	if replayedID := profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "create-item", createItem, 200, true); replayedID != createdItemID {
		t.Fatalf("CREATE_ITEM replay returned %q, want %q", replayedID, createdItemID)
	}
	withCreatedItem := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	itemCreateRevision := customSectionRevision(t, withCreatedItem)
	if itemCreateRevision == savedRevision {
		t.Fatal("CREATE_ITEM did not change the aggregate revision")
	}
	createdItem := findCustomSectionItem(t, withCreatedItem, createdItemID)
	assertCustomItemShape(t, createdItem)
	if createdItem["startYear"] != nil || createdItem["startMonth"] != nil ||
		createdItem["endYear"] != nil || createdItem["endMonth"] != nil {
		t.Fatalf("new item dates = %#v, want null dates", createdItem)
	}

	incompleteItem := copyCustomSectionMap(createdItem)
	delete(incompleteItem, "startYear")
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "missing-item-date", map[string]any{
		"action": "SAVE_ITEM", "sectionId": "custom-section-original",
		"revision": itemCreateRevision, "item": incompleteItem,
	}, 400, false)
	if afterInvalid := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders); !reflect.DeepEqual(withCreatedItem, afterInvalid) {
		t.Fatal("SAVE_ITEM with an omitted date changed the aggregate")
	}

	updatedItem := copyCustomSectionMap(createdItem)
	updatedItem["title"] = "Updated custom item"
	updatedItem["subtitle"] = "Updated subtitle"
	updatedItem["startYear"], updatedItem["startMonth"] = nil, nil
	updatedItem["endYear"], updatedItem["endMonth"] = nil, nil
	updatedItem["current"] = true
	updatedItem["details"] = "Updated item details"
	updatedItem["link"] = "https://example.test/custom"
	updatedItem["onResumes"] = false
	saveItem := map[string]any{
		"action": "SAVE_ITEM", "sectionId": "custom-section-original",
		"revision": itemCreateRevision, "item": updatedItem,
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "save-item", saveItem, 204, false)
	savedWithItem := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	itemSaveRevision := customSectionRevision(t, savedWithItem)
	savedItem := findCustomSectionItem(t, savedWithItem, createdItemID)
	assertCustomItemShape(t, savedItem)
	if itemSaveRevision == itemCreateRevision || !reflect.DeepEqual(updatedItem, savedItem) {
		t.Fatalf("SAVE_ITEM result = %#v", savedWithItem)
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "save-item", saveItem, 204, true)
	if replayed := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders); !reflect.DeepEqual(savedWithItem, replayed) {
		t.Fatal("exact SAVE_ITEM replay changed the aggregate")
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "stale-item-save", map[string]any{
		"action": "SAVE_ITEM", "sectionId": "custom-section-original",
		"revision": itemCreateRevision, "item": updatedItem,
	}, 409, false)

	beforeOrder := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	beforeOrderRevision := customSectionRevision(t, beforeOrder)
	originalOrder := customSectionItemIDs(t, beforeOrder)
	if len(originalOrder) != 2 {
		t.Fatalf("item order before REORDER = %v", originalOrder)
	}
	reorderedIDs := []string{originalOrder[1], originalOrder[0]}
	reorder := map[string]any{
		"action": "REORDER", "sectionId": "custom-section-original",
		"revision": beforeOrderRevision, "ids": reorderedIDs,
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "reorder", reorder, 204, false)
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "reorder", reorder, 204, true)
	ordered := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	orderedRevision := customSectionRevision(t, ordered)
	if orderedRevision == beforeOrderRevision || !reflect.DeepEqual(customSectionItemIDs(t, ordered), reorderedIDs) {
		t.Fatalf("REORDER result = %#v", ordered)
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "stale-reorder", map[string]any{
		"action": "REORDER", "sectionId": "custom-section-original",
		"revision": beforeOrderRevision, "ids": originalOrder,
	}, 409, false)
	for _, invalid := range []struct {
		name string
		ids  []string
	}{
		{"missing", reorderedIDs[:1]},
		{"foreign", []string{reorderedIDs[0], foreignItemID}},
		{"duplicate", []string{reorderedIDs[0], reorderedIDs[0]}},
	} {
		profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "invalid-reorder-"+invalid.name, map[string]any{
			"action": "REORDER", "sectionId": "custom-section-original",
			"revision": orderedRevision, "ids": invalid.ids,
		}, 409, false)
	}
	if afterRejected := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders); !reflect.DeepEqual(ordered, afterRejected) {
		t.Fatal("rejected REORDER changed the aggregate")
	}

	itemSnapshot := findCustomSectionItem(t, ordered, createdItemID)
	removeItemRevision := customSectionRevision(t, ordered)
	removeItem := map[string]any{
		"action": "REMOVE_ITEM", "sectionId": "custom-section-original",
		"revision": removeItemRevision, "item": itemSnapshot,
	}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-item", removeItem, 204, false)
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-item", removeItem, 204, true)
	afterItemRemoval := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	if len(customSectionItems(t, afterItemRemoval)) != 1 || customSectionRevision(t, afterItemRemoval) == removeItemRevision {
		t.Fatalf("REMOVE_ITEM result = %#v", afterItemRemoval)
	}
	restoreItem := map[string]any{
		"action": "RESTORE_ITEM", "sectionId": "custom-section-original",
		"revision": removeItemRevision, "item": itemSnapshot,
	}
	otherDevice := bearer(e.issueToken(t, false))
	profileEntryPost(t, e, "custom-sections", "profile-1", otherDevice, "remove-item", restoreItem, 409, false)
	tamperedItem := copyCustomSectionMap(itemSnapshot)
	tamperedItem["title"] = "Tampered item"
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-item", map[string]any{
		"action": "RESTORE_ITEM", "sectionId": "custom-section-original",
		"revision": removeItemRevision, "item": tamperedItem,
	}, 409, false)
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-item", restoreItem, 204, false)
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-item", restoreItem, 204, true)
	afterItemRestore := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	restoredItem := findCustomSectionItem(t, afterItemRestore, createdItemID)
	if !reflect.DeepEqual(itemSnapshot, restoredItem) || customSectionRevision(t, afterItemRestore) == customSectionRevision(t, afterItemRemoval) {
		t.Fatalf("RESTORE_ITEM did not preserve the item: %#v", afterItemRestore)
	}

	sectionSnapshot := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	// A browser item save does not update the section timestamp.
	e.database.Exec(`UPDATE "CustomItem" SET details=? WHERE id=?`, "Edited in browser", createdItemID)
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "old-delete", map[string]any{
		"action": "REMOVE", "section": sectionSnapshot,
	}, 409, false)
	sectionSnapshot = readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	if findCustomSectionItem(t, sectionSnapshot, createdItemID)["details"] != "Edited in browser" {
		t.Fatal("stale removal lost the browser edit")
	}
	removeSection := map[string]any{"action": "REMOVE", "section": sectionSnapshot}
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-section", removeSection, 204, false)
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-section", removeSection, 204, true)
	if response := e.request(t, "GET", customSectionsPath("profile-1", "custom-section-original"), nil, writeHeaders); response.Code != 404 {
		t.Fatalf("REMOVE retained section: %d %s", response.Code, response.Body.String())
	}
	restoreSection := map[string]any{"action": "RESTORE", "section": sectionSnapshot}
	profileEntryPost(t, e, "custom-sections", "profile-1", otherDevice, "remove-section", restoreSection, 409, false)
	tamperedSection := copyCustomSectionMap(sectionSnapshot)
	tamperedSection["title"] = "Tampered section"
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-section", map[string]any{
		"action": "RESTORE", "section": tamperedSection,
	}, 409, false)
	// The last child ID is now in use elsewhere. No partial restore or
	// success receipt should survive the conflict.
	e.database.Exec(`UPDATE "CustomItem" SET id=? WHERE id='custom-item-foreign'`, createdItemID)
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-section", restoreSection, 409, false)
	if len(readCustomSections(t, e, "profile-1", writeHeaders)) != 1 {
		t.Fatal("conflicting child left a partially restored section")
	}
	e.database.Exec(`UPDATE "CustomItem" SET id='custom-item-foreign' WHERE id=?`, createdItemID)
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-section", restoreSection, 204, false)
	profileEntryPost(t, e, "custom-sections", "profile-1", writeHeaders, "remove-section", restoreSection, 204, true)
	restoredSection := readCustomSection(t, e, "profile-1", "custom-section-original", writeHeaders)
	expectedRestored := copyCustomSectionMap(sectionSnapshot)
	expectedRestored["revision"] = customSectionRevision(t, restoredSection)
	if !reflect.DeepEqual(expectedRestored, restoredSection) || customSectionRevision(t, restoredSection) == customSectionRevision(t, sectionSnapshot) {
		t.Fatalf("RESTORE changed section contents or failed to refresh revision: %#v", restoredSection)
	}
	if got := frozenProfileEntries(t, e); got != frozen {
		t.Fatal("editing custom sections rewrote a frozen sent snapshot")
	}
}

func seedCustomSections(t *testing.T, e *testAPI) {
	t.Helper()
	created := e.database.Now.Add(-2*time.Hour).UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
	e.database.Exec(`INSERT INTO "CustomSection" ("id","profileId","title","format","countsAs","createdAt","updatedAt")
		VALUES (?,?,?,?,?,?,?)`,
		"custom-section-original", "profile-1", "Original custom section", "ENTRIES", "WORK_EXPERIENCE", created, created)
	e.database.Exec(`INSERT INTO "CustomItem" (
		"id","sectionId","title","subtitle","startYear","startMonth","endYear","endMonth",
		"current","details","link","onResumes","sort","createdAt","updatedAt"
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		"custom-item-original", "custom-section-original", "Original custom item", "Original subtitle",
		2020, 4, nil, nil, false, "Original item details", "https://example.test/original", true, 0, created, created)
	e.database.Exec(`INSERT INTO "CustomSection" ("id","profileId","title","format","countsAs","createdAt","updatedAt")
		VALUES (?,?,?,?,?,?,?)`,
		"custom-section-foreign", "profile-2", "Foreign custom section", "ENTRIES", "EDUCATION", created, created)
	e.database.Exec(`INSERT INTO "CustomItem" (
		"id","sectionId","title","subtitle","startYear","startMonth","endYear","endMonth",
		"current","details","link","onResumes","sort","createdAt","updatedAt"
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		"custom-item-foreign", "custom-section-foreign", "Foreign item", "", nil, nil, nil, nil,
		false, "", "", true, 0, created, created)
}

func customSectionsPath(profileID, sectionID string) string {
	path := "/api/mobile/v1/profile/custom-sections?profileId=" + profileID
	if sectionID != "" {
		path += "&sectionId=" + sectionID
	}
	return path
}

func readCustomSections(t *testing.T, e *testAPI, profileID string, headers map[string]string) []map[string]any {
	t.Helper()
	response := e.request(t, "GET", customSectionsPath(profileID, ""), nil, headers)
	if response.Code != 200 {
		t.Fatalf("GET custom sections: %d %s", response.Code, response.Body.String())
	}
	payload := decodeBody[map[string]any](t, response)
	assertCustomKeys(t, payload, "profileId", "sections")
	if payload["profileId"] != profileID {
		t.Fatalf("custom sections profileId = %#v, want %q", payload["profileId"], profileID)
	}
	raw, ok := payload["sections"].([]any)
	if !ok {
		t.Fatalf("custom sections has type %T", payload["sections"])
	}
	sections := make([]map[string]any, 0, len(raw))
	for _, value := range raw {
		section, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("custom section has type %T", value)
		}
		assertCustomSectionSummaryShape(t, section)
		sections = append(sections, section)
	}
	return sections
}

func readCustomSection(t *testing.T, e *testAPI, profileID, sectionID string, headers map[string]string) map[string]any {
	t.Helper()
	response := e.request(t, "GET", customSectionsPath(profileID, sectionID), nil, headers)
	if response.Code != 200 {
		t.Fatalf("GET custom section %q: %d %s", sectionID, response.Code, response.Body.String())
	}
	payload := decodeBody[map[string]any](t, response)
	assertCustomKeys(t, payload, "profileId", "section")
	if payload["profileId"] != profileID {
		t.Fatalf("custom section profileId = %#v, want %q", payload["profileId"], profileID)
	}
	section, ok := payload["section"].(map[string]any)
	if !ok {
		t.Fatalf("custom section has type %T", payload["section"])
	}
	assertCustomSectionShape(t, section)
	if section["id"] != sectionID {
		t.Fatalf("custom section id = %#v, want %q", section["id"], sectionID)
	}
	return section
}

func assertCustomSectionSummaryShape(t *testing.T, section map[string]any) {
	t.Helper()
	assertCustomKeys(t, section, "id", "title", "format", "countsAs")
}

func assertCustomSectionShape(t *testing.T, section map[string]any) {
	t.Helper()
	assertCustomKeys(t, section, "id", "title", "format", "countsAs", "revision", "items")
	if _, ok := section["id"].(string); !ok {
		t.Fatalf("custom section id has type %T", section["id"])
	}
	customSectionRevision(t, section)
	for _, item := range customSectionItems(t, section) {
		assertCustomItemShape(t, item)
	}
}

func assertCustomItemShape(t *testing.T, item map[string]any) {
	t.Helper()
	assertCustomKeys(t, item, "id", "title", "subtitle", "startYear", "startMonth", "endYear", "endMonth", "current", "details", "link", "onResumes")
}

func assertCustomKeys(t *testing.T, value map[string]any, keys ...string) {
	t.Helper()
	if len(value) != len(keys) {
		t.Fatalf("fields = %#v, want exactly %v", value, keys)
	}
	for _, key := range keys {
		if _, ok := value[key]; !ok {
			t.Fatalf("fields = %#v, missing %q", value, key)
		}
	}
}

func customSectionRevision(t *testing.T, section map[string]any) string {
	t.Helper()
	revision, ok := section["revision"].(string)
	if !ok || revision == "" {
		t.Fatalf("custom section revision = %#v", section["revision"])
	}
	return revision
}

func customSectionItems(t *testing.T, section map[string]any) []map[string]any {
	t.Helper()
	raw, ok := section["items"].([]any)
	if !ok {
		t.Fatalf("custom section items has type %T", section["items"])
	}
	items := make([]map[string]any, 0, len(raw))
	for _, value := range raw {
		item, ok := value.(map[string]any)
		if !ok {
			t.Fatalf("custom item has type %T", value)
		}
		items = append(items, item)
	}
	return items
}

func findCustomSectionItem(t *testing.T, section map[string]any, id string) map[string]any {
	t.Helper()
	for _, item := range customSectionItems(t, section) {
		if item["id"] == id {
			return item
		}
	}
	t.Fatalf("custom item %q not found in section %q", id, section["id"])
	return nil
}

func customSectionItemIDs(t *testing.T, section map[string]any) []string {
	t.Helper()
	items := customSectionItems(t, section)
	ids := make([]string, 0, len(items))
	for _, item := range items {
		id, ok := item["id"].(string)
		if !ok {
			t.Fatalf("custom item id has type %T", item["id"])
		}
		ids = append(ids, id)
	}
	return ids
}

func copyCustomSectionMap(value map[string]any) map[string]any {
	copy := make(map[string]any, len(value))
	for key, field := range value {
		copy[key] = field
	}
	return copy
}
