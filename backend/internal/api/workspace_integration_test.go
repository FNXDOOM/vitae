//go:build integration

package api

import (
	"encoding/json"
	"strings"
	"testing"
)

const workspaceEndpoint = "/api/mobile/v1/workspace?profileId=profile-1&area="

type workspaceFact struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Sort int    `json:"sort"`
}

type workspaceFactView struct {
	Revision string          `json:"revision"`
	Items    []workspaceFact `json:"items"`
}

type workspaceCommandResult struct {
	OK bool `json:"ok"`
}

func TestWorkspaceFeatureFlags(t *testing.T) {
	areas := []struct {
		name  string
		area  string
		setOn func(*testAPI, bool)
	}{
		{name: "facts", area: "facts", setOn: func(e *testAPI, on bool) { e.server.config.WorkspaceFacts = on }},
		{name: "preferences", area: "preferences", setOn: func(e *testAPI, on bool) { e.server.config.WorkspacePreferences = on }},
		{name: "agent", area: "agent", setOn: func(e *testAPI, on bool) { e.server.config.WorkspaceAgent = on }},
		{name: "startups", area: "startups", setOn: func(e *testAPI, on bool) { e.server.config.WorkspaceStartups = on }},
		{name: "applications", area: "applications", setOn: func(e *testAPI, on bool) { e.server.config.WorkspaceApplications = on }},
		{name: "postings", area: "postings", setOn: func(e *testAPI, on bool) { e.server.config.WorkspacePostings = on }},
		{name: "gap", area: "gap", setOn: func(e *testAPI, on bool) { e.server.config.WorkspaceGap = on }},
		{name: "jump", area: "jump", setOn: func(e *testAPI, on bool) { e.server.config.WorkspaceJump = on }},
	}

	for _, area := range areas {
		t.Run(area.name, func(t *testing.T) {
			e := newTestAPI(t)
			writer := bearer(e.issueToken(t, false))
			reader := bearer(e.issueToken(t, true))
			path := workspaceEndpoint + area.area

			if response := e.request(t, "GET", path, nil, writer); response.Code != 404 {
				t.Fatalf("disabled GET: %d %s", response.Code, response.Body.String())
			}
			if response := e.request(t, "POST", path, map[string]any{
				"revision": "disabled", "action": "ADD", "text": "Not saved",
			}, map[string]string{
				"Authorization": writer["Authorization"], "Idempotency-Key": "workspace-disabled",
			}); response.Code != 404 {
				t.Fatalf("disabled POST: %d %s", response.Code, response.Body.String())
			}

			area.setOn(e, true)
			if response := e.request(t, "GET", path, nil, nil); response.Code != 401 {
				t.Fatalf("unauthenticated GET: %d %s", response.Code, response.Body.String())
			}
			view := workspaceRead(t, e, path, writer)
			if len(view) < 2 {
				t.Fatalf("%s GET omitted area-specific fields: %#v", area.area, view)
			}
			if read := e.request(t, "GET", path, nil, reader); read.Code != 200 {
				t.Fatalf("read-only GET: %d %s", read.Code, read.Body.String())
			}
		})
	}
}

func TestWorkspaceConcurrentFacts(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.WorkspaceFacts = true
	const path = workspaceEndpoint + "facts"
	h := bearer(e.issueToken(t, false))
	first := workspaceFacts(t, e, path, h)
	h["Idempotency-Key"] = "workspace-duplicate-test"
	duplicate := `{"revision":"` + first.Revision + `","action":"ADD","text":"Ambiguous","confirmShared":false,"confirmShared":true}`
	if r := e.request(t, "POST", path, duplicate, h); r.Code != 400 {
		t.Fatalf("duplicate consent: %d", r.Code)
	}
	start := make(chan struct{})
	result := make(chan int, 2)
	for _, text := range []string{"left", "right"} {
		go func() {
			<-start
			body := map[string]any{"revision": first.Revision, "action": "ADD", "text": text, "confirmShared": true}
			result <- e.request(t, "POST", path, body, map[string]string{"Authorization": h["Authorization"], "Idempotency-Key": "workspace-race-" + text}).Code
		}()
	}
	close(start)
	a, b := <-result, <-result
	if !((a == 200 && b == 409) || (b == 200 && a == 409)) || len(workspaceFacts(t, e, path, h).Items) != len(first.Items)+1 {
		t.Fatalf("expected exactly one committed change: %d %d", a, b)
	}
}

func TestWorkspaceFactsAndUndo(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.WorkspaceFacts = true
	e.server.config.WorkspaceApplications = true
	writer := bearer(e.pairDevice(t))
	otherDevice := bearer(e.pairDevice(t))
	reader := bearer(e.issueToken(t, true))
	sharedPath := workspaceEndpoint + "facts"
	scopedPath := sharedPath + "&applicationId=app-sent"

	if response := e.request(t, "GET", sharedPath, nil, nil); response.Code != 401 {
		t.Fatalf("unauthenticated GET: %d %s", response.Code, response.Body.String())
	}
	if response := e.request(t, "GET", sharedPath+"&extra=1", nil, writer); response.Code != 400 {
		t.Fatalf("unknown query parameter: %d %s", response.Code, response.Body.String())
	}
	initial := workspaceFacts(t, e, sharedPath, writer)
	if len(initial.Items) != 0 {
		t.Fatalf("unexpected seeded facts: %#v", initial.Items)
	}
	if response := e.request(t, "POST", sharedPath, map[string]any{
		"revision": initial.Revision, "action": "ADD", "confirmShared": true, "text": "Missing key",
	}, writer); response.Code != 400 {
		t.Fatalf("missing idempotency key: %d %s", response.Code, response.Body.String())
	}

	add := map[string]any{
		"revision": initial.Revision, "action": "ADD", "confirmShared": true, "text": "Built reliable APIs",
	}
	workspacePost(t, e, sharedPath, writer, "workspace-fact-add", add, 200, false)
	workspacePost(t, e, sharedPath, writer, "workspace-fact-add", add, 200, true)
	changedRetry := map[string]any{
		"revision": initial.Revision, "action": "ADD", "confirmShared": true, "text": "Different fact",
	}
	workspacePost(t, e, sharedPath, writer, "workspace-fact-add", changedRetry, 409, false)

	afterAdd := workspaceFacts(t, e, sharedPath, writer)
	if len(afterAdd.Items) != 1 || afterAdd.Items[0].Text != "Built reliable APIs" || afterAdd.Items[0].ID == "" {
		t.Fatalf("ADD did not persist the shared fact: %#v", afterAdd)
	}
	fact := afterAdd.Items[0]
	if otherProfile := workspaceFacts(t, e, strings.Replace(sharedPath, "profile-1", "profile-2", 1), writer); len(otherProfile.Items) != 1 || otherProfile.Items[0] != fact {
		t.Fatalf("shared fact is not visible on the other profile: %#v", otherProfile.Items)
	}

	if response := e.request(t, "POST", sharedPath, map[string]any{
		"revision": afterAdd.Revision, "action": "ADD", "text": "Missing shared consent",
	}, map[string]string{
		"Authorization": writer["Authorization"], "Idempotency-Key": "workspace-fact-no-consent",
	}); response.Code != 400 {
		t.Fatalf("shared ADD without confirmation: %d %s", response.Code, response.Body.String())
	}
	if response := e.request(t, "POST", sharedPath, map[string]any{
		"revision": afterAdd.Revision, "action": "ADD", "confirmShared": true, "text": "Read-only write",
	}, map[string]string{
		"Authorization": reader["Authorization"], "Idempotency-Key": "workspace-fact-readonly",
	}); response.Code != 403 {
		t.Fatalf("read-only write: %d %s", response.Code, response.Body.String())
	}

	edit := map[string]any{
		"revision": afterAdd.Revision, "action": "EDIT", "confirmShared": true, "id": fact.ID, "text": "Built resilient APIs",
	}
	workspacePost(t, e, sharedPath, writer, "workspace-fact-edit", edit, 200, false)
	workspacePost(t, e, sharedPath, writer, "workspace-fact-stale", edit, 409, false)
	afterEdit := workspaceFacts(t, e, sharedPath, writer)
	if len(afterEdit.Items) != 1 || afterEdit.Items[0].ID != fact.ID || afterEdit.Items[0].Text != "Built resilient APIs" {
		t.Fatalf("EDIT result: %#v", afterEdit.Items)
	}
	fact = afterEdit.Items[0]

	removeKey := "workspace-fact-remove"
	remove := map[string]any{
		"revision": afterEdit.Revision, "action": "REMOVE", "confirmShared": true, "id": fact.ID,
	}
	workspacePost(t, e, sharedPath, writer, removeKey, remove, 200, false)
	workspacePost(t, e, sharedPath, writer, removeKey, remove, 200, true)
	afterRemove := workspaceFacts(t, e, sharedPath, writer)
	if len(afterRemove.Items) != 0 {
		t.Fatalf("REMOVE left the fact visible: %#v", afterRemove.Items)
	}
	var retained int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "Fact" WHERE id=` + workspaceSQLLiteral(fact.ID)).Scan(&retained); err != nil || retained != 0 {
		t.Fatalf("removed fact text remains on the server (%d rows): %v", retained, err)
	}

	undo := map[string]any{
		"revision": afterRemove.Revision, "action": "UNDO", "confirmShared": true,
		"id": fact.ID, "text": fact.Text, "sort": fact.Sort, "removalKey": removeKey,
	}
	invalidUndos := []struct {
		name string
		body map[string]any
	}{
		{name: "wrong-id", body: workspaceWith(undo, "id", "not-the-removed-fact")},
		{name: "wrong-text", body: workspaceWith(undo, "text", "tampered text")},
		{name: "wrong-removal-key", body: workspaceWith(undo, "removalKey", "workspace-unknown-removal")},
	}
	for _, test := range invalidUndos {
		t.Run("undo/"+test.name, func(t *testing.T) {
			response := e.request(t, "POST", sharedPath, test.body, map[string]string{
				"Authorization": writer["Authorization"], "Idempotency-Key": "workspace-" + test.name,
			})
			if response.Code == 200 || (response.Code != 400 && response.Code != 403 && response.Code != 409) {
				t.Fatalf("invalid undo was not rejected: %d %s", response.Code, response.Body.String())
			}
		})
	}
	otherDeviceResponse := e.request(t, "POST", sharedPath, undo, map[string]string{
		"Authorization": otherDevice["Authorization"], "Idempotency-Key": "workspace-undo-other-device",
	})
	if otherDeviceResponse.Code == 200 || (otherDeviceResponse.Code != 400 && otherDeviceResponse.Code != 403 && otherDeviceResponse.Code != 409) {
		t.Fatalf("another device reused the removal key: %d %s", otherDeviceResponse.Code, otherDeviceResponse.Body.String())
	}
	withoutConsent := workspaceWith(undo, "confirmShared", false)
	workspacePost(t, e, sharedPath, writer, "workspace-undo-no-consent", withoutConsent, 400, false)

	undoKey := "workspace-fact-undo"
	workspacePost(t, e, sharedPath, writer, undoKey, undo, 200, false)
	workspacePost(t, e, sharedPath, writer, undoKey, undo, 200, true)
	afterUndo := workspaceFacts(t, e, sharedPath, writer)
	if len(afterUndo.Items) != 1 || afterUndo.Items[0] != fact {
		t.Fatalf("UNDO did not restore the client-cached fact: %#v", afterUndo.Items)
	}
	var storedText string
	if err := e.database.DB.QueryRow(`SELECT text FROM "Fact" WHERE id=` + workspaceSQLLiteral(fact.ID)).Scan(&storedText); err != nil || storedText != fact.Text {
		t.Fatalf("restored fact text = %q, want %q: %v", storedText, fact.Text, err)
	}

	scopedBefore := workspaceFacts(t, e, scopedPath, writer)
	scopedAdd := map[string]any{
		"revision": scopedBefore.Revision, "action": "ADD", "text": "Only for this application",
	}
	workspacePost(t, e, scopedPath, writer, "workspace-fact-app-add", scopedAdd, 200, false)
	scopedAfter := workspaceFacts(t, e, scopedPath, writer)
	sharedAfter := workspaceFacts(t, e, sharedPath, writer)
	if len(scopedAfter.Items) != 1 || scopedAfter.Items[0].Text != "Only for this application" {
		t.Fatalf("application-scoped fact missing: %#v", scopedAfter.Items)
	}
	if len(sharedAfter.Items) != 1 || sharedAfter.Items[0] != fact {
		t.Fatalf("application-scoped fact leaked into shared facts: %#v", sharedAfter.Items)
	}

	blank := map[string]any{
		"revision": scopedAfter.Revision, "action": "ADD", "text": "",
	}
	workspacePost(t, e, scopedPath, writer, "workspace-fact-app-blank", blank, 200, false)
	scopedAfter = workspaceFacts(t, e, scopedPath, writer)
	foundBlank := false
	for _, item := range scopedAfter.Items {
		if item.Text == "" {
			foundBlank = true
		}
	}
	if !foundBlank {
		t.Fatalf("blank application fact was not retained: %#v", scopedAfter.Items)
	}
	for count := len(scopedAfter.Items); count < 50; count++ {
		current := workspaceFacts(t, e, scopedPath, writer)
		body := map[string]any{
			"revision": current.Revision, "action": "ADD", "text": "Application fact",
		}
		workspacePost(t, e, scopedPath, writer, "workspace-fact-app-fill-"+strings.Repeat("x", count), body, 200, false)
	}
	full := workspaceFacts(t, e, scopedPath, writer)
	if len(full.Items) != 50 {
		t.Fatalf("application fact limit fixture has %d facts, want 50", len(full.Items))
	}
	workspacePost(t, e, scopedPath, writer, "workspace-fact-app-over-limit", map[string]any{
		"revision": full.Revision, "action": "ADD", "text": "One too many",
	}, 409, false)
	var appFactCount int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM "Fact" WHERE "applicationId"='app-sent'`).Scan(&appFactCount); err != nil || appFactCount != 50 {
		t.Fatalf("application fact rows = %d, want 50: %v", appFactCount, err)
	}
}

func TestWorkspacePortalConsent(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.WorkspacePreferences = true
	h := bearer(e.issueToken(t, false))
	const path = workspaceEndpoint + "preferences"
	e.database.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('portals',?,?)`,
		`{"ARBEITSAGENTUR":{"on":true,"fields":{},"acceptedAt":null},"OTHER":{"fields":{"host":"keep.example"},"on":true}}`, e.database.Now)
	view := workspaceRead(t, e, path, h)
	if strings.Contains(string(view["items"]), "keep.example") || view["portals"] != nil {
		t.Fatal("portal configuration exposed")
	}
	workspacePost(t, e, path, h, "workspace-current-consent", map[string]any{"revision": workspaceRevision(t, view), "action": "ACCEPT", "confirm": true}, 200, false)
	assertWorkspaceSettingContains(t, e, "portals", `"acceptedAt":"`)
	assertWorkspaceSettingContains(t, e, "portals", `"host":"keep.example"`)
	assertWorkspaceSettingContains(t, e, "portals", `"on":true`)
	if string(workspaceRead(t, e, path, h)["accepted"]) != "true" {
		t.Fatal("current consent not visible")
	}
	e.server.config.DisableArbeitsagentur = true
	view = workspaceRead(t, e, path, h)
	if string(view["offered"]) != "false" {
		t.Fatal("disabled portal still offered")
	}
	workspacePost(t, e, path, h, "workspace-disabled-consent", map[string]any{"revision": workspaceRevision(t, view), "action": "ACCEPT", "confirm": true}, 403, false)
}

func TestWorkspacePreferencesAgentAndStartups(t *testing.T) {
	e := newTestAPI(t)
	writer := bearer(e.issueToken(t, false))
	preferencesPath := workspaceEndpoint + "preferences"

	e.server.config.WorkspacePreferences = true
	preferences := workspaceRead(t, e, preferencesPath, writer)
	preferenceCommands := []struct {
		name   string
		action string
		fields map[string]any
	}{
		{name: "period", action: "PERIOD", fields: map[string]any{"period": "90d"}},
		{name: "days", action: "DAYS", fields: map[string]any{"days": 14}},
		{name: "employers", action: "EMPLOYERS", fields: map[string]any{"text": "Example Co\nNorthwind"}},
		{name: "hide", action: "HIDE", fields: map[string]any{}},
		{name: "accept", action: "ACCEPT", fields: map[string]any{"confirm": true}},
	}
	staleRevision := workspaceRevision(t, preferences)
	for _, command := range preferenceCommands {
		current := workspaceRevision(t, workspaceRead(t, e, preferencesPath, writer))
		body := map[string]any{"revision": current, "action": command.action}
		for key, value := range command.fields {
			body[key] = value
		}
		workspacePost(t, e, preferencesPath, writer, "workspace-preference-"+command.name, body, 200, false)
	}
	staleBody := map[string]any{"revision": staleRevision, "action": "DAYS", "days": 15}
	workspacePost(t, e, preferencesPath, writer, "workspace-preference-stale", staleBody, 409, false)
	workspacePost(t, e, preferencesPath, writer, "workspace-preference-no-confirm", map[string]any{
		"revision": workspaceRevision(t, workspaceRead(t, e, preferencesPath, writer)), "action": "ACCEPT",
	}, 400, false)

	assertWorkspaceSettingContains(t, e, "dashboardPeriod", "90d")
	assertWorkspaceSettingContains(t, e, "quietDays", "14")
	assertWorkspaceSettingContains(t, e, "excludedEmployers", "Example Co")

	e.server.config.WorkspaceAgent = true
	agentPath := workspaceEndpoint + "agent"
	agentBefore := workspaceRead(t, e, agentPath, writer)
	if strings.Contains(string(agentBefore["profiles"]), `"defaults"`) {
		t.Fatal("profile defaults exposed while profile features disabled")
	}
	e.server.config.ProfileTarget = true
	e.server.config.ProfileBasics = true
	e.database.Exec(`UPDATE "Profile" SET "levelFrom"='mid',"levelTo"='senior' WHERE id='profile-1'`)
	e.database.Exec(`INSERT INTO "ProfileField" ("key",value,"updatedAt") VALUES ('city','Berlin',?) ON CONFLICT ("key") DO UPDATE SET value='Berlin'`, e.database.Now)
	e.database.Exec(`INSERT INTO "ProfileField" ("key",value,"updatedAt") VALUES ('country','  ALEMANÍA  ',?) ON CONFLICT ("key") DO UPDATE SET value='  ALEMANÍA  '`, e.database.Now)
	agentBefore = workspaceRead(t, e, agentPath, writer)
	for _, field := range []string{`"place":"Berlin"`, `"country":"de"`, `"experience":"mid"`, `"experienceTo":"senior"`} {
		if !strings.Contains(string(agentBefore["profiles"]), field) {
			t.Fatalf("missing agent default %s", field)
		}
	}
	query := map[string]any{
		"keywords": "platform engineer", "place": "Berlin", "country": "de", "radiusKm": nil,
		"remoteOnly": false, "postedWithin": "any",
	}
	save := map[string]any{
		"revision": workspaceRevision(t, agentBefore), "action": "SAVE", "name": "Platform roles",
		"profileId": "profile-1", "enabled": true, "query": query,
	}
	workspacePost(t, e, agentPath, writer, "workspace-agent-save", save, 200, false)
	workspacePost(t, e, agentPath, writer, "workspace-agent-save", save, 200, true)

	var searchID string
	var enabled bool
	var storedQuery string
	if err := e.database.DB.QueryRow(`SELECT id,enabled,CAST(query AS TEXT) FROM "AgentSearch" WHERE name='Platform roles' AND "profileId"='profile-1'`).
		Scan(&searchID, &enabled, &storedQuery); err != nil {
		t.Fatalf("read saved agent search: %v", err)
	}
	if searchID == "" || !enabled || !strings.Contains(storedQuery, "platform engineer") {
		t.Fatalf("saved agent search: id=%q enabled=%t query=%s", searchID, enabled, storedQuery)
	}

	enable := map[string]any{
		"revision": workspaceRevision(t, workspaceRead(t, e, agentPath, writer)),
		"action":   "ENABLE", "id": searchID, "enabled": false,
	}
	workspacePost(t, e, agentPath, writer, "workspace-agent-enable", enable, 200, false)
	if err := e.database.DB.QueryRow(`SELECT enabled FROM "AgentSearch" WHERE id=` + workspaceSQLLiteral(searchID)).Scan(&enabled); err != nil || enabled {
		t.Fatalf("ENABLE did not disable search: enabled=%t err=%v", enabled, err)
	}

	e.database.Exec(`INSERT INTO "AgentSearch" (id,"profileId",name,query,enabled,sort,"updatedAt")
		VALUES ('workspace-search-before','profile-1','Earlier',`+e.database.JSONPlaceholder()+`,true,0,?),
		       ('workspace-search-after','profile-1','Later',`+e.database.JSONPlaceholder()+`,true,2,?)`,
		`{"keywords":"earlier"}`, e.database.Now, `{"keywords":"later"}`, e.database.Now)
	e.database.Exec(`UPDATE "AgentSearch" SET sort=1 WHERE id=` + workspaceSQLLiteral(searchID))
	move := map[string]any{
		"revision": workspaceRevision(t, workspaceRead(t, e, agentPath, writer)),
		"action":   "MOVE", "id": searchID, "direction": "up",
	}
	workspacePost(t, e, agentPath, writer, "workspace-agent-move", move, 200, false)
	var movedSort, earlierSort int
	if err := e.database.DB.QueryRow(`SELECT sort FROM "AgentSearch" WHERE id=` + workspaceSQLLiteral(searchID)).Scan(&movedSort); err != nil {
		t.Fatal(err)
	}
	if err := e.database.DB.QueryRow(`SELECT sort FROM "AgentSearch" WHERE id='workspace-search-before'`).Scan(&earlierSort); err != nil {
		t.Fatal(err)
	}
	if movedSort >= earlierSort {
		t.Fatalf("MOVE up did not place search before its neighbor: moved=%d earlier=%d", movedSort, earlierSort)
	}

	settings := map[string]any{
		"revision": workspaceRevision(t, workspaceRead(t, e, agentPath, writer)),
		"action":   "SETTINGS", "changes": map[string]any{"hour": 9, "maxDrafts": 4},
	}
	workspacePost(t, e, agentPath, writer, "workspace-agent-settings", settings, 200, false)
	assertWorkspaceSettingContains(t, e, "agentHour", "9")
	assertWorkspaceSettingContains(t, e, "agentMaxDrafts", "4")

	e.server.config.WorkspaceStartups = true
	startupsPath := workspaceEndpoint + "startups"
	e.database.Exec(`INSERT INTO "Startup" (
		id,source,"externalId",company,roles,emails,links,reasons,"profileId",status,"updatedAt"
	) VALUES (
		'workspace-startup','fixture','workspace-startup','Northwind',
		`+e.database.JSONPlaceholder()+`,`+e.database.JSONPlaceholder()+`,`+e.database.JSONPlaceholder()+`,`+e.database.JSONPlaceholder()+`,
		'profile-1','NEW',?
	)`,
		`["engineer"]`, `[]`, `[]`, `[]`, e.database.Now)

	status := map[string]any{
		"revision": workspaceRevision(t, workspaceRead(t, e, startupsPath, writer)),
		"action":   "STATUS", "id": "workspace-startup", "status": "SAVED",
	}
	workspacePost(t, e, startupsPath, writer, "workspace-startup-status", status, 200, false)
	var startupStatus, notes string
	if err := e.database.DB.QueryRow(`SELECT status,notes FROM "Startup" WHERE id='workspace-startup'`).Scan(&startupStatus, &notes); err != nil || startupStatus != "SAVED" {
		t.Fatalf("startup status=%q notes=%q: %v", startupStatus, notes, err)
	}
	noteCommand := map[string]any{
		"revision": workspaceRevision(t, workspaceRead(t, e, startupsPath, writer)),
		"action":   "NOTES", "id": "workspace-startup", "notes": "Follow up next week",
	}
	workspacePost(t, e, startupsPath, writer, "workspace-startup-notes", noteCommand, 200, false)
	if err := e.database.DB.QueryRow(`SELECT notes FROM "Startup" WHERE id='workspace-startup'`).Scan(&notes); err != nil || notes != "Follow up next week" {
		t.Fatalf("startup notes=%q: %v", notes, err)
	}
	if response := e.request(t, "POST", startupsPath, map[string]any{
		"revision": workspaceRevision(t, workspaceRead(t, e, startupsPath, writer)),
		"action":   "STATUS", "id": "workspace-startup", "status": "UNKNOWN",
	}, map[string]string{
		"Authorization": writer["Authorization"], "Idempotency-Key": "workspace-startup-invalid-status",
	}); response.Code != 400 {
		t.Fatalf("unknown startup status accepted: %d %s", response.Code, response.Body.String())
	}

	removeStartupDisabled := map[string]any{
		"revision": workspaceRevision(t, workspaceRead(t, e, startupsPath, writer)),
		"action":   "REMOVE", "id": "workspace-startup", "confirm": true,
	}
	workspacePost(t, e, startupsPath, writer, "workspace-startup-remove-disabled", removeStartupDisabled, 403, false)
	if count := countWorkspaceRows(t, e, `"Startup"`, "workspace-startup"); count != 1 {
		t.Fatalf("disabled startup deletion changed database: %d rows", count)
	}

	deletion := map[string]any{
		"revision": workspaceRevision(t, workspaceRead(t, e, agentPath, writer)),
		"action":   "DELETE", "id": searchID, "confirm": true,
	}
	workspacePost(t, e, agentPath, writer, "workspace-agent-delete", deletion, 403, false)
	if count := countWorkspaceRows(t, e, `"AgentSearch"`, searchID); count != 1 {
		t.Fatalf("disabled agent deletion changed database: %d rows", count)
	}
	e.server.config.WorkspaceDeletion = true
	workspacePost(t, e, agentPath, writer, "workspace-agent-delete", deletion, 200, false)
	workspacePost(t, e, agentPath, writer, "workspace-agent-delete", deletion, 200, true)
	if count := countWorkspaceRows(t, e, `"AgentSearch"`, searchID); count != 0 {
		t.Fatalf("agent DELETE left %d rows", count)
	}

	removeStartup := map[string]any{
		"revision": workspaceRevision(t, workspaceRead(t, e, startupsPath, writer)),
		"action":   "REMOVE", "id": "workspace-startup", "confirm": true,
	}
	workspacePost(t, e, startupsPath, writer, "workspace-startup-remove", removeStartup, 200, false)
	workspacePost(t, e, startupsPath, writer, "workspace-startup-remove", removeStartup, 200, true)
	if count := countWorkspaceRows(t, e, `"Startup"`, "workspace-startup"); count != 0 {
		t.Fatalf("startup REMOVE left %d rows", count)
	}
}

func workspaceRead(t *testing.T, e *testAPI, path string, headers map[string]string) map[string]json.RawMessage {
	t.Helper()
	response := e.request(t, "GET", path, nil, headers)
	if response.Code != 200 {
		t.Fatalf("GET %s: %d %s", path, response.Code, response.Body.String())
	}
	view := decodeBody[map[string]json.RawMessage](t, response)
	if _, ok := view["revision"]; !ok {
		t.Fatalf("GET %s omitted revision: %s", path, response.Body.String())
	}
	var revision string
	if err := json.Unmarshal(view["revision"], &revision); err != nil || revision == "" {
		t.Fatalf("GET %s returned invalid revision %q: %v", path, revision, err)
	}
	return view
}

func workspaceFacts(t *testing.T, e *testAPI, path string, headers map[string]string) workspaceFactView {
	t.Helper()
	response := e.request(t, "GET", path, nil, headers)
	if response.Code != 200 {
		t.Fatalf("GET %s: %d %s", path, response.Code, response.Body.String())
	}
	view := decodeBody[workspaceFactView](t, response)
	if view.Revision == "" || view.Items == nil {
		t.Fatalf("invalid facts response: %#v", view)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(response.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	if _, exists := raw["undo"]; exists {
		t.Fatalf("GET facts must not expose server-side undo data: %s", response.Body.String())
	}
	var itemShapes struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &itemShapes); err != nil {
		t.Fatal(err)
	}
	for index, item := range itemShapes.Items {
		if _, ok := item["id"]; !ok {
			t.Fatalf("fact item %d omitted id: %s", index, response.Body.String())
		}
		if _, ok := item["text"]; !ok {
			t.Fatalf("fact item %d omitted text: %s", index, response.Body.String())
		}
		var sort int
		if err := json.Unmarshal(item["sort"], &sort); err != nil {
			t.Fatalf("fact item %d has no integer sort: %s", index, response.Body.String())
		}
	}
	return view
}

func workspaceRevision(t *testing.T, view map[string]json.RawMessage) string {
	t.Helper()
	var revision string
	if err := json.Unmarshal(view["revision"], &revision); err != nil || revision == "" {
		t.Fatalf("invalid workspace revision %s: %v", view["revision"], err)
	}
	return revision
}

func workspacePost(
	t *testing.T,
	e *testAPI,
	path string,
	identity map[string]string,
	key string,
	body any,
	want int,
	replay bool,
) {
	t.Helper()
	response := e.request(t, "POST", path, body, map[string]string{
		"Authorization": identity["Authorization"], "Idempotency-Key": key,
	})
	gotReplay := response.Header().Get("Idempotency-Replayed") == "true"
	if response.Code != want || gotReplay != replay {
		t.Fatalf("%s: want %d replay=%t, got %d replay=%t: %s",
			key, want, replay, response.Code, gotReplay, response.Body.String())
	}
	if want == 200 {
		result := decodeBody[workspaceCommandResult](t, response)
		if !result.OK {
			t.Fatalf("%s returned ok=false: %s", key, response.Body.String())
		}
	}
}

func workspaceWith(body map[string]any, key string, value any) map[string]any {
	copy := make(map[string]any, len(body))
	for field, current := range body {
		copy[field] = current
	}
	copy[key] = value
	return copy
}

func assertWorkspaceSettingContains(t *testing.T, e *testAPI, key, want string) {
	t.Helper()
	var value string
	if err := e.database.DB.QueryRow(`SELECT value FROM "Setting" WHERE "key"=` + workspaceSQLLiteral(key)).Scan(&value); err != nil {
		t.Fatalf("read setting %q: %v", key, err)
	}
	if !strings.Contains(value, want) {
		t.Fatalf("setting %q = %q, want it to contain %q", key, value, want)
	}
}

func countWorkspaceRows(t *testing.T, e *testAPI, table, id string) int {
	t.Helper()
	var count int
	if err := e.database.DB.QueryRow(`SELECT COUNT(*) FROM ` + table + ` WHERE id=` + workspaceSQLLiteral(id)).Scan(&count); err != nil {
		t.Fatalf("count %s row %q: %v", table, id, err)
	}
	return count
}

func workspaceSQLLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}
