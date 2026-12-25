//go:build integration

package api

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

type profileEntryOrderItem struct {
	ID       string `json:"id"`
	Revision string `json:"revision"`
}

type profileEntryOrderView struct {
	ProfileID string                  `json:"profileId"`
	Section   string                  `json:"section"`
	Order     string                  `json:"order"`
	Revision  string                  `json:"revision"`
	Items     []profileEntryOrderItem `json:"items"`
}

func TestProfileEntryOrder(t *testing.T) {
	sections := []struct {
		name, table, labelColumn, settingKey string
	}{
		{"experience", `"Experience"`, "role", "experienceOrder"},
		{"projects", `"Project"`, "name", "projectOrder"},
		{"education", `"Education"`, "degree", "educationOrder"},
	}

	for _, section := range sections {
		t.Run(section.name, func(t *testing.T) {
			e := newTestAPI(t)
			db := e.database
			writer := bearer(e.issueToken(t, false))
			reader := bearer(e.issueToken(t, true))
			path := func(profileID string) string {
				return "/api/mobile/v1/profile/entry-order?profileId=" + profileID + "&section=" + section.name
			}
			setSectionFlag := func(enabled bool) {
				switch section.name {
				case "experience":
					e.server.config.ProfileExperience = enabled
				case "projects":
					e.server.config.ProfileProjects = enabled
				case "education":
					e.server.config.ProfileEducation = enabled
				}
			}
			db.Exec(`UPDATE "Profile" SET settings=`+db.JSONPlaceholder()+` WHERE id='profile-1'`,
				`{"baseThemeId":"paper","custom":{"retained":true},"unrelated":17,"experienceOrder":"date","projectOrder":"date","educationOrder":"date"}`)
			seed := func(id, profileID string, year, month any, sort int, updatedAt time.Time) {
				label := "Original " + id
				switch section.name {
				case "experience":
					db.Exec(`INSERT INTO "Experience" (id,"profileId",role,"startYear","startMonth",sort,"updatedAt")
						VALUES (?,?,?,?,?,?,?)`, id, profileID, label, year, month, sort, updatedAt)
				case "projects":
					db.Exec(`INSERT INTO "Project" (id,"profileId",name,"startYear","startMonth",sort,"updatedAt")
						VALUES (?,?,?,?,?,?,?)`, id, profileID, label, year, month, sort, updatedAt)
				case "education":
					db.Exec(`INSERT INTO "Education" (id,"profileId",degree,school,"startYear","startMonth",sort,"updatedAt")
						VALUES (?,?,?,?,?,?,?,?)`, id, profileID, label, "School", year, month, sort, updatedAt)
				}
			}
			entries := []struct {
				id    string
				year  any
				month any
				sort  int
			}{
				{"new", 2024, 1, 9},
				{"tie-b", 2021, 1, 3},
				{"tie-a", 2021, 1, 3},
				{"tie-low", 2021, 1, 1},
				{"monthless", 2021, nil, 0},
				{"older", 2020, 11, 2},
				{"missing-year", nil, 12, -1},
			}
			for i, entry := range entries {
				seed(entry.id, "profile-1", entry.year, entry.month, entry.sort, db.Now.Add(time.Duration(i)*time.Minute))
			}
			seed("foreign", "profile-2", 2025, 12, 0, db.Now)
			db.Exec(`INSERT INTO "Skill" (id,"profileId",name,"group",sort,"createdAt")
				VALUES ('entry-skill','profile-1','Entry skill','',0,CURRENT_TIMESTAMP)`)
			switch section.name {
			case "experience":
				db.Exec(`INSERT INTO "ExperienceSkill" ("experienceId","skillId") VALUES ('new','entry-skill')`)
			case "projects":
				db.Exec(`INSERT INTO "ProjectSkill" ("projectId","skillId") VALUES ('new','entry-skill')`)
			}
			frozen := freezeProfileEntries(t, e)
			if !strings.Contains(frozen, "Original") {
				t.Fatal("frozen snapshot is missing seeded profile content")
			}

			post := func(profileID string, headers map[string]string, key string, body any, want int, replayed bool) {
				t.Helper()
				headers["Idempotency-Key"] = "profile-entry-order-" + section.name + "-" + key
				response := e.request(t, "POST", path(profileID), body, headers)
				gotReplay := response.Header().Get("Idempotency-Replayed") == "true"
				if response.Code != want || gotReplay != replayed {
					t.Fatalf("%s: want %d replay=%t, got %d replay=%t body=%s",
						key, want, replayed, response.Code, gotReplay, response.Body.String())
				}
			}
			read := func(profileID string, headers map[string]string) profileEntryOrderView {
				t.Helper()
				response := e.request(t, "GET", path(profileID), nil, headers)
				if response.Code != 200 {
					t.Fatalf("GET %s: %d %s", path(profileID), response.Code, response.Body.String())
				}
				view := decodeBody[profileEntryOrderView](t, response)
				if view.ProfileID != profileID || view.Section != section.name ||
					len(view.Revision) != 64 || strings.Trim(view.Revision, "0123456789abcdef") != "" ||
					view.Items == nil {
					t.Fatalf("invalid order response: %#v", view)
				}
				for _, item := range view.Items {
					if item.ID == "" {
						t.Fatal("entry-order item has no id")
					}
					if _, err := time.Parse(time.RFC3339Nano, item.Revision); err != nil {
						t.Fatalf("item %q revision %q is not a timestamp: %v", item.ID, item.Revision, err)
					}
				}
				return view
			}
			itemIDs := func(view profileEntryOrderView) []string {
				ids := make([]string, len(view.Items))
				for i, item := range view.Items {
					ids[i] = item.ID
				}
				return ids
			}

			setSectionFlag(false)
			e.server.config.ProfileEntryOrder = false
			if response := e.request(t, "GET", path("profile-1"), nil, writer); response.Code != 404 {
				t.Fatalf("disabled section: GET returned %d", response.Code)
			}
			post("profile-1", writer, "section-disabled", map[string]any{"order": "date"}, 404, false)
			setSectionFlag(true)
			if response := e.request(t, "GET", path("profile-1"), nil, writer); response.Code != 404 {
				t.Fatalf("entry-order flag disabled: GET returned %d", response.Code)
			}
			post("profile-1", writer, "order-disabled", map[string]any{"order": "date"}, 404, false)
			e.server.config.ProfileEntryOrder = true
			setSectionFlag(false)
			if response := e.request(t, "GET", path("profile-1"), nil, writer); response.Code != 404 {
				t.Fatalf("section flag disabled: GET returned %d", response.Code)
			}
			setSectionFlag(true)
			otherSection := "projects"
			switch section.name {
			case "projects":
				otherSection = "education"
			case "education":
				otherSection = "experience"
			}
			if response := e.request(t, "GET", "/api/mobile/v1/profile/entry-order?profileId=profile-1&section="+otherSection, nil, writer); response.Code != 404 {
				t.Fatalf("unenabled section %s: GET returned %d", otherSection, response.Code)
			}

			first := read("profile-1", writer)
			dateIDs := itemIDs(first)
			wantDateIDs := []string{"new", "tie-low", "tie-a", "tie-b", "monthless", "older", "missing-year"}
			if first.Order != "date" || !slices.Equal(dateIDs, wantDateIDs) {
				t.Fatalf("default order = %q %v, want date %v", first.Order, dateIDs, wantDateIDs)
			}
			if read("profile-1", reader).Order != "date" {
				t.Fatal("read-only device could not read the order")
			}
			post("profile-1", reader, "readonly", map[string]any{"revision": first.Revision, "order": "date"}, 403, false)

			otherProfile := read("profile-2", writer)
			if !slices.Equal(itemIDs(otherProfile), []string{"foreign"}) {
				t.Fatalf("profile isolation returned %v", itemIDs(otherProfile))
			}
			post("profile-2", writer, "profile-scope", map[string]any{
				"revision": otherProfile.Revision, "order": "manual", "ids": dateIDs,
			}, 409, false)

			manualIDs := append([]string(nil), dateIDs...)
			for left, right := 0, len(manualIDs)-1; left < right; left, right = left+1, right-1 {
				manualIDs[left], manualIDs[right] = manualIDs[right], manualIDs[left]
			}
			manualBody := map[string]any{"revision": first.Revision, "order": "manual", "ids": manualIDs}
			post("profile-1", writer, "manual", manualBody, 204, false)
			post("profile-1", writer, "manual", manualBody, 204, true)
			manual := read("profile-1", writer)
			if manual.Order != "manual" || !slices.Equal(itemIDs(manual), manualIDs) {
				t.Fatalf("manual order = %q %v, want %v", manual.Order, itemIDs(manual), manualIDs)
			}
			post("profile-1", writer, "manual", map[string]any{
				"revision": manual.Revision, "order": "date",
			}, 409, false)
			post("profile-1", writer, "manual", manualBody, 204, true)

			unknownField := map[string]any{"revision": manual.Revision, "order": "date", "unexpected": true}
			post("profile-1", writer, "unknown-field", unknownField, 400, false)
			post("profile-1", writer, "malformed", `{"revision":`, 400, false)
			duplicateIDs := append([]string(nil), manualIDs...)
			duplicateIDs[1] = duplicateIDs[0]
			post("profile-1", writer, "duplicate-ids", map[string]any{
				"revision": manual.Revision, "order": "manual", "ids": duplicateIDs,
			}, 400, false)
			post("profile-1", writer, "missing-id", map[string]any{
				"revision": manual.Revision, "order": "manual", "ids": manualIDs[:len(manualIDs)-1],
			}, 409, false)
			foreignIDs := append([]string(nil), manualIDs...)
			foreignIDs[len(foreignIDs)-1] = "foreign"
			post("profile-1", writer, "foreign-id", map[string]any{
				"revision": manual.Revision, "order": "manual", "ids": foreignIDs,
			}, 409, false)
			post("profile-1", writer, "stale-revision", map[string]any{
				"revision": first.Revision, "order": "manual", "ids": manualIDs,
			}, 409, false)

			readSorts := func() map[string]int {
				t.Helper()
				rows, err := db.DB.Query(`SELECT id,sort FROM ` + section.table + ` WHERE "profileId"='profile-1' ORDER BY id`)
				if err != nil {
					t.Fatal(err)
				}
				defer rows.Close()
				sorts := make(map[string]int, len(entries))
				for rows.Next() {
					var id string
					var sort int
					if err := rows.Scan(&id, &sort); err != nil {
						t.Fatal(err)
					}
					sorts[id] = sort
				}
				if err := rows.Err(); err != nil {
					t.Fatal(err)
				}
				return sorts
			}
			sortsBeforeReset := readSorts()
			for i := 1; i < len(manualIDs); i++ {
				if sortsBeforeReset[manualIDs[i-1]] >= sortsBeforeReset[manualIDs[i]] {
					t.Fatalf("manual sort ranks do not follow ids %v: %#v", manualIDs, sortsBeforeReset)
				}
			}
			resetBody := map[string]any{"revision": manual.Revision, "order": "date"}
			post("profile-1", writer, "reset", resetBody, 204, false)
			post("profile-1", writer, "reset", resetBody, 204, true)
			reset := read("profile-1", writer)
			sortsAfterReset := readSorts()
			// Date mode uses the latest manual ranks to break equal start dates.
			wantReset := []string{"new", "tie-b", "tie-a", "tie-low", "monthless", "older", "missing-year"}
			if reset.Order != "date" || !slices.Equal(itemIDs(reset), wantReset) || reset.Revision == manual.Revision ||
				len(sortsBeforeReset) != len(sortsAfterReset) {
				t.Fatalf("date reset = %q %v", reset.Order, itemIDs(reset))
			}
			for id, sort := range sortsBeforeReset {
				if sortsAfterReset[id] != sort {
					t.Fatalf("date reset changed sort for %q: %d -> %d", id, sort, sortsAfterReset[id])
				}
			}
			post("profile-1", writer, "stale-mode", map[string]any{
				"revision": manual.Revision, "order": "manual", "ids": manualIDs,
			}, 409, false)

			beforeBrowserEdit := read("profile-1", writer)
			db.Exec(`UPDATE `+section.table+` SET `+section.labelColumn+`=?,"updatedAt"=? WHERE id=? AND "profileId"=?`,
				"Browser edit", db.Now.Add(2*time.Hour), "new", "profile-1")
			afterBrowserEdit := read("profile-1", writer)
			if afterBrowserEdit.Revision == beforeBrowserEdit.Revision {
				t.Fatal("browser edit did not invalidate the list revision")
			}
			post("profile-1", writer, "browser-edit-stale", map[string]any{
				"revision": beforeBrowserEdit.Revision, "order": "manual", "ids": itemIDs(beforeBrowserEdit),
			}, 409, false)

			settingsText := ""
			if err := db.DB.QueryRow(`SELECT CAST(settings AS TEXT) FROM "Profile" WHERE id='profile-1'`).Scan(&settingsText); err != nil {
				t.Fatal(err)
			}
			var settings map[string]any
			if err := json.Unmarshal([]byte(settingsText), &settings); err != nil {
				t.Fatalf("decode settings %q: %v", settingsText, err)
			}
			custom, ok := settings["custom"].(map[string]any)
			if settings["baseThemeId"] != "paper" || settings["unrelated"] != float64(17) ||
				!ok || custom["retained"] != true || settings[section.settingKey] != "date" {
				t.Fatalf("order update lost profile settings: %#v", settings)
			}
			if section.name == "projects" {
				var skillID string
				if err := db.DB.QueryRow(`SELECT "skillId" FROM "ProjectSkill" WHERE "projectId"='new'`).Scan(&skillID); err != nil || skillID != "entry-skill" {
					t.Fatalf("project skill link changed: %q, %v", skillID, err)
				}
			}
			if section.name == "experience" {
				var skillID string
				if err := db.DB.QueryRow(`SELECT "skillId" FROM "ExperienceSkill" WHERE "experienceId"='new'`).Scan(&skillID); err != nil || skillID != "entry-skill" {
					t.Fatalf("experience skill link changed: %q, %v", skillID, err)
				}
			}
			if got := frozenProfileEntries(t, e); got != frozen {
				t.Fatal("entry ordering rewrote a frozen sent snapshot")
			}
			if got := read("profile-2", writer); !slices.Equal(itemIDs(got), []string{"foreign"}) || got.Order != "date" {
				t.Fatalf("profile-2 changed after profile-1 writes: %#v", got)
			}
		})
	}
}
