//go:build integration

package api

import (
	"fmt"
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestEntryOrderBoundaries(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.ProfileEntryOrder, e.server.config.ProfileProjects = true, true
	headers := bearer(e.issueToken(t, false))
	const path = "/api/mobile/v1/profile/entry-order?profileId=profile-1&section=projects"
	if r := e.request(t, "GET", path, nil, nil); r.Code != 401 {
		t.Fatalf("unauthenticated GET: %d", r.Code)
	}
	for _, suffix := range []string{"&profileId=profile-2", "&section=education", "&after=a", "&saved=true"} {
		if r := e.request(t, "GET", path+suffix, nil, headers); r.Code != 400 {
			t.Fatalf("query %s: %d", suffix, r.Code)
		}
	}
	read := func() domain.EntryOrder {
		t.Helper()
		r := e.request(t, "GET", path, nil, headers)
		if r.Code != 200 {
			t.Fatalf("order GET: %d", r.Code)
		}
		return decodeBody[domain.EntryOrder](t, r)
	}
	initial := read()
	if initial.Items == nil || len(initial.Items) != 0 || initial.Order != "date" {
		t.Fatal("expected empty date order")
	}
	const insert = `INSERT INTO "Project" (id,"profileId",name,sort,"updatedAt") VALUES `
	ids := make([]string, domain.MaxOrderedEntries)
	for batch := 0; batch < len(ids); batch += 100 {
		var values []string
		var args []any
		for i := batch; i < batch+100; i++ {
			id := fmt.Sprintf("p-%04d", i)
			ids[len(ids)-1-i] = id
			values = append(values, `(?,'profile-1','Test',?,CURRENT_TIMESTAMP)`)
			args = append(args, id, i)
		}
		e.database.Exec(insert+strings.Join(values, ","), args...)
	}
	full := read()
	if len(full.Items) != len(ids) {
		t.Fatal("truncated order")
	}
	body := map[string]any{"order": "manual", "revision": initial.Revision, "ids": ids}
	if r := e.request(t, "POST", path, body, headers); r.Code != 400 {
		t.Fatalf("missing key: %d", r.Code)
	}
	headers["Idempotency-Key"] = "profile-order-limit"
	if r := e.request(t, "POST", path, body, headers); r.Code != 409 {
		t.Fatalf("stale membership: %d", r.Code)
	}
	body["revision"] = full.Revision
	if r := e.request(t, "POST", path, body, headers); r.Code != 204 || r.Header().Get("Idempotency-Replayed") != "" {
		t.Fatalf("failed write consumed the key or maximum order failed: %d", r.Code)
	}
	manual := read()
	if len(manual.Items) != len(ids) {
		t.Fatal("incomplete manual order")
	}
	for i, item := range manual.Items {
		if item.ID != ids[i] || !item.Revision.After(full.Items[len(ids)-1-i].Revision) {
			t.Fatalf("incorrect entry at rank %d", i)
		}
	}
	e.database.Exec(insert + `('extra','profile-1','Extra',1000,CURRENT_TIMESTAMP)`)
	if r := e.request(t, "GET", path, nil, headers); r.Code != 409 {
		t.Fatalf("oversize read: %d", r.Code)
	}
	headers["Idempotency-Key"] = "profile-order-overflow"
	body["revision"] = manual.Revision
	if r := e.request(t, "POST", path, body, headers); r.Code != 409 {
		t.Fatalf("oversize write: %d", r.Code)
	}
}

func TestEntryOrderConcurrentWrites(t *testing.T) {
	e := newTestAPI(t)
	e.server.config.ProfileEntryOrder, e.server.config.ProfileProjects, e.server.config.ProfileEducation = true, true, true
	token := e.issueToken(t, false)
	const path = "/api/mobile/v1/profile/entry-order?profileId=profile-1&section="
	e.database.Exec(`INSERT INTO "Project" (id,"profileId",name,sort,"updatedAt") VALUES
		('a','profile-1','A',0,CURRENT_TIMESTAMP),('b','profile-1','B',1,CURRENT_TIMESTAMP)`)
	e.database.Exec(`INSERT INTO "Education" (id,"profileId",degree,school,sort,"updatedAt") VALUES ('c','profile-1','C','School',0,CURRENT_TIMESTAMP)`)
	read := func(section string) domain.EntryOrder {
		t.Helper()
		r := e.request(t, "GET", path+section, nil, bearer(token))
		if r.Code != 200 {
			t.Fatalf("order GET: %d", r.Code)
		}
		return decodeBody[domain.EntryOrder](t, r)
	}
	results := make(chan int, 2)
	post := func(section, revision, key string, ids ...string) {
		h := bearer(token)
		h["Idempotency-Key"] = "concurrent-order-" + key
		results <- e.request(t, "POST", path+section, map[string]any{"revision": revision, "order": "manual", "ids": ids}, h).Code
	}
	rev := read("projects").Revision
	go post("projects", rev, "one", "b", "a")
	go post("projects", rev, "two", "a", "b")
	a, b := <-results, <-results
	if !(a == 204 && b == 409 || a == 409 && b == 204) {
		t.Fatalf("competing orders: %d %d", a, b)
	}
	projects, education := read("projects"), read("education")
	if projects.Order != "manual" || education.Order != "date" {
		t.Fatal("wrong section preference")
	}
	go post("projects", projects.Revision, "three", "b", "a")
	go post("education", education.Revision, "four", "c")
	a, b = <-results, <-results
	if a != 204 || b != 204 || read("education").Order != "manual" || read("projects").Items[0].ID != "b" {
		t.Fatalf("independent section changes: %d %d", a, b)
	}
}
