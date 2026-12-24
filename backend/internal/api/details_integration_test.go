//go:build integration

package api

import "testing"

func TestApplicationDetails(t *testing.T) {
	e := newTestAPI(t)
	headers := bearer(e.pairDevice(t))
	const base = "/api/mobile/v1/applications/app-other"
	const path = base + "/details?profileId=profile-2"
	read := func() applicationResponse {
		return decodeBody[applicationResponse](t, e.request(t, "GET", base+"?profileId=profile-2", nil, headers))
	}
	original := read()
	changes := map[string]any{"company": " Bücher ", "role": "Editor", "location": "Berlin", "mode": "Hybrid", "salary": "€82k", "postingUrl": "example.org/job", "deadline": "2028-02-29"}
	body := map[string]any{"revision": original.Revision, "changes": changes}
	post := func(url, key string, want int, replay bool) {
		headers["Idempotency-Key"] = "details-operation-" + key
		res := e.request(t, "POST", url, body, headers)
		if res.Code != want || (res.Header().Get("Idempotency-Replayed") == "true") != replay {
			t.Fatalf("%s %d want %d: %s", key, res.Code, want, res.Body.String())
		}
	}
	post(path, "first", 404, false)
	e.server.config.ApplicationDetails = true
	post(base+"/details?profileId=profile-1", "first", 404, false)
	for _, v := range []any{"2027-02-29", nil, "2026-12-23T00:00:00Z"} {
		changes["deadline"] = v
		post(path, "first", 400, false)
	}
	changes["deadline"] = "2028-02-29"
	for _, link := range []string{"https://name@example.org/job", "https://:443", "ftp://example.org/job"} {
		changes["postingUrl"] = link
		post(path, "first", 400, false)
	}
	changes["postingUrl"] = "example.org/job"
	changes["status"] = "SENT"
	post(path, "first", 400, false)
	delete(changes, "status")
	post(path, "first", 204, false)
	post(path, "first", 204, true)
	row := read()
	if row.Title != original.Title {
		t.Fatal("overwrote custom title")
	}
	if row.Company != "Bücher" || row.Role != "Editor" || row.PostingURL != "https://example.org/job" || row.Deadline == nil || *row.Deadline != "2028-02-29" || row.Revision == original.Revision || row.Status != original.Status {
		t.Fatal("details not saved")
	}
	body["changes"] = map[string]string{"deadline": ""}
	post(path, "first", 409, false)
	post(path, "second", 409, false)
	body["revision"] = row.Revision
	post(path, "second", 204, false)
	edited := read()
	if edited.Deadline != nil || edited.Company != row.Company || edited.Title != row.Title || !edited.UpdatedAt.After(row.UpdatedAt) {
		t.Fatal("partial update changed other fields or reused revision")
	}
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	post(path, "second", 403, false)
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	e.database.Exec(`UPDATE "Application" SET title='Editor · Bücher' WHERE id='app-other'`)
	body["revision"] = edited.Revision
	body["changes"] = map[string]string{"company": "", "role": ""}
	post(path, "rename", 400, false)
	body["changes"] = map[string]string{"role": "Writer"}
	post(path, "rename", 204, false)
	if read().Title != "Writer · Bücher" {
		t.Fatal("derived title not refreshed")
	}
	e.database.Exec(`UPDATE "Application" SET "archivedAt"=? WHERE id='app-other'`, "2026-12-22T00:00:00Z")
	post(path, "rename", 404, false)
	const sent = "/api/mobile/v1/applications/app-sent"
	before := decodeBody[applicationResponse](t, e.request(t, "GET", sent+"?profileId=profile-1", nil, headers))
	body["revision"] = before.Revision
	body["changes"] = map[string]string{"company": "Different", "mode": "Remote"}
	post(sent+"/details?profileId=profile-1", "sent", 409, false)
	body["changes"] = map[string]string{"salary": "Posted salary"}
	post(sent+"/details?profileId=profile-1", "sent", 204, false)
	after := decodeBody[applicationResponse](t, e.request(t, "GET", sent+"?profileId=profile-1", nil, headers))
	if after.Company != before.Company || after.Mode != before.Mode || after.Salary != "Posted salary" || !after.SentAt.Equal(*before.SentAt) {
		t.Fatal("sent data changed")
	}
}
