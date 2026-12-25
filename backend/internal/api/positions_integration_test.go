//go:build integration

package api

import (
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestPositionsJourney(t *testing.T) {
	env := newTestAPI(t)
	headers := bearer(env.pairDevice(t))
	path := "/api/mobile/v1/positions"
	query := "?profileId=profile-1"
	if env.request(t, "GET", path+query, nil, headers).Code != 404 {
		t.Fatal("positions enabled by default")
	}
	env.server.config.Positions = true
	const revision = "2026-01-04T12:00:00.000Z"
	env.database.Exec(`INSERT INTO "Posting" (id,source,"externalId",company,title,description,url,"updatedAt") VALUES
	('post-1','portal','one','Studio','Editor','Full posting','https://example.org/job',?)`, revision)
	env.database.Exec(`INSERT INTO "PostingScore" (source,"externalId","profileId",score,reasons,"redFlags","scoredWith","updatedAt")
		VALUES ('portal','one','profile-1',83,'[]','[]','test',?)`, revision)
	list := func(q string) []domain.Position {
		res := env.request(t, "GET", path+q, nil, headers)
		if res.Code != 200 {
			t.Fatalf("list: %d %s", res.Code, res.Body.String())
		}
		return decodeBody[struct {
			Items []domain.Position `json:"items"`
		}](t, res).Items
	}
	items := list(query)
	if len(items) != 1 || items[0].Score == nil || *items[0].Score != 83 || list("?profileId=profile-2")[0].Score != nil {
		t.Fatal("score scope")
	}
	save := path + "/post-1/save" + query
	env.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true`)
	if len(list(query)) != 1 || env.request(t, "POST", save, map[string]string{"revision": revision}, headers).Code != 403 {
		t.Fatal("read-only access must allow browsing only")
	}
	env.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=false`)
	for _, status := range []int{204, 409} {
		res := env.request(t, "POST", save, map[string]string{"revision": revision}, headers)
		if res.Code != status {
			t.Fatalf("save: %d %s", res.Code, res.Body.String())
		}
	}
	if len(list(query)) != 0 {
		t.Fatal("saved posting still in deck")
	}
	saved := list(query + "&saved=true")[0]
	headers["Idempotency-Key"] = "position-create-test-key"
	body := map[string]any{"positionId": saved.ID, "positionRevision": saved.Revision, "profileId": "profile-1", "company": "Studio", "role": "Editor", "status": "DRAFT"}
	env.database.Exec(`UPDATE "Posting" SET url='invalid:posting' WHERE id='post-1'`)
	if res := env.request(t, "POST", "/api/mobile/v1/applications", body, headers); res.Code != 409 {
		t.Fatalf("invalid source link should block creating a draft: %d", res.Code)
	}
	env.database.Exec(`UPDATE "Posting" SET url='https://example.org/job' WHERE id='post-1'`)
	for _, status := range []int{201, 200, 409} {
		if status == 409 {
			headers["Idempotency-Key"] = "different-create-test-key"
		}
		res := env.request(t, "POST", "/api/mobile/v1/applications", body, headers)
		if res.Code != status || status != 409 && !strings.Contains(res.Body.String(), "example.org/job") {
			t.Fatalf("draft: %d %s", res.Code, res.Body.String())
		}
	}
	if len(list(query+"&saved=true")) != 0 {
		t.Fatal("linked posting still available")
	}
	var n int
	if err := env.database.DB.QueryRow(`SELECT COUNT(*) FROM "Application" WHERE "postingText"='Full posting'`).Scan(&n); err != nil || n != 1 {
		t.Fatal("expected exactly one draft", err)
	}
}

func TestUnsavePosition(t *testing.T) {
	env := newTestAPI(t)
	env.server.config.Positions = true
	token := bearer(env.issueToken(t, false))
	readonly := bearer(env.issueToken(t, true))
	const path = "/api/mobile/v1/positions/saved/unsave?profileId="
	const rev = "2026-01-04T12:00:00.000Z"
	env.database.Exec(`INSERT INTO "Posting" (id,source,"externalId",company,title,description,url,"savedAt","updatedAt")
		VALUES ('saved','portal','one','Studio','Editor','Full posting','https://example.org/job',?,?)`, rev, rev)
	check := func(headers map[string]string, profile, revision string, want int) {
		t.Helper()
		r := env.request(t, "POST", path+profile, map[string]string{"revision": revision}, headers)
		if r.Code != want {
			t.Fatalf("unsave: got %d want %d: %s", r.Code, want, r.Body.String())
		}
	}
	check(token, "profile-1", rev, 404)
	env.server.config.PositionUnsave = true
	check(nil, "profile-1", rev, 401)
	check(readonly, "profile-1", rev, 403)
	check(token, "missing", rev, 404)
	check(token, "profile-1", "bad", 400)
	check(token, "profile-1", "2026-01-01T00:00:00Z", 409)
	check(token, "profile-1", rev, 204)
	check(token, "profile-1", rev, 409)
	var intact bool
	if err := env.database.DB.QueryRow(`SELECT "savedAt" IS NULL AND "seenAt" IS NULL AND "dismissedAt" IS NULL FROM "Posting" WHERE id='saved'`).Scan(&intact); err != nil || !intact {
		t.Fatalf("unsave must preserve the posting and unrelated marks: %v", err)
	}
	items, err := env.database.Store.Positions(t.Context(), "profile-2", "", false)
	if err != nil || len(items) != 1 || items[0].ID != "saved" {
		t.Fatalf("unsaved posting missing from shared library: %v", err)
	}
	check(token, "profile-1", items[0].Revision.Format(time.RFC3339Nano), 409)
}
