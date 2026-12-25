//go:build integration

package api

import (
	"fmt"
	"strings"
	"testing"
)

func TestReferencePrivacyAndPaging(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.ProfileReferences = true
	headers := bearer(e.issueToken(t, false))
	const path = "/api/mobile/v1/profile/references?profileId=profile-1"
	if r := e.request(t, "GET", path, nil, nil); r.Code != 401 {
		t.Fatalf("unauthenticated reference read: %d", r.Code)
	}
	db := e.database
	stamp := db.Now.UTC().Format("2006-01-02T15:04:05.000") + "+00:00"
	db.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('includeRefs','false',?)`, stamp)
	const insert = `INSERT INTO "Reference" (id,"profileId",sort,"createdAt","updatedAt") VALUES (?,?,0,?,?)`
	db.Exec(insert, "other", "profile-2", stamp, stamp)
	for i := 26; i > 0; i-- {
		db.Exec(insert, fmt.Sprintf("r%02d", i), "profile-1", stamp, stamp)
	}
	first := readProfileEntryPage(t, e, "references", "profile-1", headers, "")
	if len(first.Items) != 25 || first.NextCursor == nil || *first.NextCursor != "r25" {
		t.Fatal("wrong cursor for tied references")
	}
	for i, entry := range first.Items {
		if entry["id"] != fmt.Sprintf("r%02d", i+1) {
			t.Fatal("unstable reference order")
		}
	}
	last := readProfileEntryPage(t, e, "references", "profile-1", headers, *first.NextCursor)
	if len(last.Items) != 1 || last.Items[0]["id"] != "r26" || last.NextCursor != nil {
		t.Fatal("wrong final page")
	}
	for query, status := range map[string]int{"&after=other": 409, "&after=absent": 409, "&after=r25&after=r26": 400, "&saved=true": 400, "&profileId=profile-2": 400} {
		if r := e.request(t, "GET", path+query, nil, headers); r.Code != status {
			t.Fatalf("%s: HTTP %d", query, r.Code)
		}
	}
	entry := last.Items[0]
	const contact = "private-contact@example.test"
	entry["email"] = contact
	save := map[string]any{"action": "SAVE", "entry": entry}
	profileEntryPost(t, e, "references", "profile-1", headers, "privacy", save, 204, false)
	read := e.request(t, "GET", path+"&after=r25", nil, headers)
	if read.Code != 200 || read.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(read.Body.String(), contact) {
		t.Fatal("contact missing or cacheable")
	}
	var sharing string
	if err := db.DB.QueryRow(`SELECT value FROM "Setting" WHERE "key"='includeRefs'`).Scan(&sharing); err != nil || sharing != "false" {
		t.Fatal("reference save changed the sharing preference")
	}
	var count int
	if err := db.DB.QueryRow(`SELECT COUNT(*) FROM "MobileRequest" WHERE operation LIKE '%private-contact%' OR "resourceId" LIKE '%private-contact%'`).Scan(&count); err != nil || count != 0 {
		t.Fatal("reference contact leaked into a replay receipt")
	}
	entry["name"] = strings.Repeat("a", 17000)
	profileEntryPost(t, e, "references", "profile-1", headers, "size", save, 413, false)
	if r := e.request(t, "GET", "/api/mobile/v1/profile/references?profileId=profile-2", nil, headers); r.Code != 200 || strings.Contains(r.Body.String(), contact) {
		t.Fatal("reference visible across profiles")
	}
}
