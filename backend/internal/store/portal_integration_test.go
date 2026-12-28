//go:build integration

package store_test

import (
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func portalID(t *testing.T, e *storetest.Env) string {
	t.Helper()
	var id string
	if err := e.DB.QueryRow(`SELECT id FROM "Job"`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestPortalPageOwnershipAndReplay(t *testing.T) {
	e, f := storetest.SeedPortal(t)
	ctx := t.Context()
	if _, err := e.Store.StartPortalSearch(ctx, f.Command, e.Now); err != nil {
		t.Fatal(err)
	}
	first, ok, err := e.Store.ClaimPortalSearch(ctx, portalID(t, e))
	if err != nil || !ok {
		t.Fatal("claim", err)
	}
	cursor := "offset:20"
	page := jobsearch.Page{Next: &cursor, Postings: []jobsearch.FoundPosting{{Source: jobsearch.Freehire, ExternalID: "first", Title: "Engineer", Company: "Alpha", Description: "First posting"}}}
	if n, err := e.Store.CompletePortalSearch(ctx, first, page); err != nil || n != 1 {
		t.Fatal("first", n, err)
	}
	next := f.Command
	next.Query = nil
	next.PreviousRequestKey = f.Command.RequestKey
	next.RequestKey = "second-page-request"
	e.Exec(`INSERT INTO "PersonalToken" (id,name,hash,"passwordFingerprint","readOnly","createdAt") VALUES ('other-portal','Other','different','fp',false,?)`, e.Now)
	foreign := next
	foreign.TokenID = "other-portal"
	if _, err := e.Store.StartPortalSearch(ctx, foreign, e.Now); !errors.Is(err, store.ErrNotFound) {
		t.Fatal("foreign receipt", err)
	}
	type response struct {
		result jobsearch.SearchResult
		err    error
	}
	responses := make(chan response, 2)
	for range 2 {
		go func() { result, err := e.Store.StartPortalSearch(ctx, next, e.Now); responses <- response{result, err} }()
	}
	a, b := <-responses, <-responses
	if a.err != nil || b.err != nil || a.result.Replayed == b.result.Replayed || a.result.Status != "QUEUED" || b.result.Status != "QUEUED" {
		t.Fatalf("duplicate submissions: %+v %+v", a, b)
	}
	if ids, err := e.Store.PortalQueue(ctx, 1, false); err != nil || len(ids) != 0 {
		t.Fatal("disabled queue", ids, err)
	}
	ids, err := e.Store.PortalQueue(ctx, 2, true)
	if err != nil || len(ids) != 1 {
		t.Fatal("page queue", ids, err)
	}
	second, ok, err := e.Store.ClaimPortalSearch(ctx, ids[0])
	if err != nil || !ok || second.Offset != 20 || second.SearchID != first.SearchID {
		t.Fatalf("second claim: %+v %v", second, err)
	}
	if err := e.Store.RecoverPortalQueue(ctx, false); err != nil {
		t.Fatal(err)
	}
	page.Postings = append(page.Postings, jobsearch.FoundPosting{Source: jobsearch.Freehire, ExternalID: "second", Title: "Reporter", Company: "Beta", Description: "Second posting"})
	if _, err := e.Store.CompletePortalSearch(ctx, second, page); !errors.Is(err, store.ErrConflict) {
		t.Fatal("repeated cursor", err)
	}
	cursor = "offset:40"
	if n, err := e.Store.CompletePortalSearch(ctx, second, page); err != nil || n != 2 {
		t.Fatal("second", n, err)
	}
	if res, err := e.Store.StartPortalSearch(ctx, next, e.Now); err != nil || !res.More || !res.Replayed || res.Found != 2 {
		t.Fatal("replay", res, err)
	}
	stale := next
	stale.RequestKey = "other-page-request"
	if _, err := e.Store.StartPortalSearch(ctx, stale, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("stale continuation", err)
	}
	stale.PreviousRequestKey = next.RequestKey
	if _, err := e.Store.StartPortalSearch(ctx, stale, e.Now); err != nil {
		t.Fatal("third page", err)
	}
	if ids, err := e.Store.PortalQueue(ctx, 2, true); err != nil || len(ids) != 1 {
		t.Fatal("extra pages", ids, err)
	}
}

func TestPortalRevokedDuringRequest(t *testing.T) {
	e, f := storetest.SeedPortal(t)
	if _, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); err != nil {
		t.Fatal(err)
	}
	execution, claimed, err := e.Store.ClaimPortalSearch(t.Context(), portalID(t, e))
	if err != nil || !claimed {
		t.Fatal(err)
	}
	e.Exec(`DELETE FROM "PersonalToken" WHERE id='portal-token'`)
	page := jobsearch.Page{Postings: []jobsearch.FoundPosting{{Source: jobsearch.Freehire, ExternalID: "late", Title: "Late result"}}}
	if _, err = e.Store.CompletePortalSearch(t.Context(), execution, page); err == nil {
		t.Fatal("late result was saved after revocation")
	}
	var count int
	if err := e.DB.QueryRow(`SELECT count(*) FROM "Posting" WHERE source='FREEHIRE'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("late findings=%d %v", count, err)
	}
}

func TestPortalLegacySettingsSuppressEnvironment(t *testing.T) {
	e, f := storetest.SeedPortal(t)
	e.Exec(`DELETE FROM "Setting" WHERE key='portals'`)
	for _, key := range []string{"jsearchKeyEnc", "adzunaKeyEnc", "adzunaAppId", "arbeitsagenturAcceptedAt"} {
		e.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES (?,?,?)`, key, "2026-12-12T00:00:00Z", e.Now)
		if _, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); !errors.Is(err, store.ErrConflict) {
			t.Fatalf("saved %s allowed environment fallback: %v", key, err)
		}
		e.Exec(`DELETE FROM "Setting" WHERE key=?`, key)
	}
	if result, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); err != nil || result.Status != "QUEUED" {
		t.Fatal("environment opt-in", err)
	}
}

func TestPortalCommandReplayAndPause(t *testing.T) {
	e, f := storetest.SeedPortal(t)
	result, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now)
	if err != nil || result.Status != "QUEUED" || result.Replayed {
		t.Fatalf("start=%+v %v", result, err)
	}
	f.JobID = portalID(t, e)
	second, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now)
	if err != nil || !second.Replayed || second.Status != "QUEUED" {
		t.Fatalf("replay=%+v err=%v", second, err)
	}
	status, err := e.Store.StartPortalSearch(t.Context(), jobsearch.Command{TokenID: f.Command.TokenID, ProfileID: f.Command.ProfileID, RequestKey: f.Command.RequestKey}, e.Now)
	if err != nil || status.Status != "QUEUED" {
		t.Fatalf("status=%+v %v", status, err)
	}
	changed := f.Command
	changedQuery := f.Query
	changedQuery.RemoteOnly = true
	changed.Query = &changedQuery
	if _, err := e.Store.StartPortalSearch(t.Context(), changed, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("changed request = %v", err)
	}
	ids, err := e.Store.QueuedPortalJobIDs(t.Context(), 100)
	if err != nil || len(ids) != 1 || ids[0] != f.JobID {
		t.Fatalf("queued=%v %v", ids, err)
	}
	e.Exec(`INSERT INTO "PortalCatalog" (id,withdrawn) VALUES (1,?)`, `[{"id":"FREEHIRE","reason":"fixture pause","withdrawnAt":"2026-12-27T12:00:00Z"}]`)
	f.Command.RequestKey = "portal-paused-request-key"
	if _, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("paused portal = %v", err)
	}
	var newJobs int
	if err := e.DB.QueryRow(`SELECT count(*) FROM "Job"`).Scan(&newJobs); err != nil || newJobs != 1 {
		t.Fatalf("paused portal created job: %d %v", newJobs, err)
	}
	e.Exec(`INSERT INTO "Setting" (key,value,"updatedAt") VALUES ('portalWithdrawalsKept',?,?)`, `{"FREEHIRE":"2026-12-26T12:00:00Z"}`, e.Now)
	if _, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("outdated consent: %v", err)
	}
	e.Exec(`UPDATE "Setting" SET value=? WHERE key='portalWithdrawalsKept'`, `{"FREEHIRE":"2026-12-27T12:00:00Z"}`)
	if result, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); err != nil || result.Status != "QUEUED" {
		t.Fatalf("current consent: %+v %v", result, err)
	}
}

func TestPortalConcurrentLegacyReplay(t *testing.T) {
	e, f := storetest.SeedPortal(t)
	f.Command.Query.Keywords = "Go & <jobs> \u2028a\u2029b"
	type outcome struct {
		result jobsearch.SearchResult
		err    error
	}
	results := make(chan outcome, 2)
	for range 2 {
		go func() {
			r, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now)
			results <- outcome{r, err}
		}()
	}
	a, b := <-results, <-results
	if a.err != nil || b.err != nil || a.result.Replayed == b.result.Replayed {
		t.Fatalf("concurrent search: %+v %+v", a, b)
	}
	var operation string
	if err := e.DB.QueryRow(`SELECT operation FROM "MobileRequest"`).Scan(&operation); err != nil {
		t.Fatal(err)
	}
	legacy := `{"keywords":"Go & <jobs> ` + "\u2028a\u2029b" + `","place":"Berlin","country":"nl","radiusKm":25,"remoteOnly":false,"postedWithin":"any"}`
	if operation != "portal-search:"+auth.HashToken(legacy) {
		t.Fatal("receipt not compatible with JSON.stringify")
	}
	old, _ := json.Marshal(f.Command.Query)
	e.Exec(`UPDATE "MobileRequest" SET operation=?`, "portal-search:"+auth.HashToken(string(old)))
	if replay, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); err != nil || !replay.Replayed {
		t.Fatal("older receipt replay failed", err)
	}
}

func TestPortalCompletionMergesAndExcludes(t *testing.T) {
	e, f := storetest.SeedPortal(t)
	if _, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); err != nil {
		t.Fatal(err)
	}
	id := portalID(t, e)
	execution, claimed, err := e.Store.ClaimPortalSearch(t.Context(), id)
	if err != nil || !claimed {
		t.Fatalf("claim = %+v %v", execution, err)
	}
	if _, claimed, err = e.Store.ClaimPortalSearch(t.Context(), id); err != nil || claimed {
		t.Fatalf("duplicate claim %v %v", claimed, err)
	}
	remote := false
	page := jobsearch.Page{Postings: []jobsearch.FoundPosting{{Source: jobsearch.Freehire, ExternalID: "linked", Title: "Senior Backend engineer", Company: "Northwind GmbH", Place: "Berlin", URL: "https://careers.northwind.example/jobs/123", Remote: &remote, Description: "A shorter preview", Complete: false}, {Source: jobsearch.Freehire, ExternalID: "excluded", Title: "Go engineer", Company: "Banned Consulting", Description: "Never enters library", Complete: true}}}
	duplicate := page.Postings[0]
	duplicate.ExternalID = "same-job-second-source-id"
	page.Postings = append(page.Postings, duplicate)
	count, err := e.Store.CompletePortalSearch(t.Context(), execution, page)
	if err != nil || count != 1 {
		t.Fatalf("completion=%d %v", count, err)
	}
	if _, err = e.Store.CompletePortalSearch(t.Context(), execution, page); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("second completion = %v", err)
	}
	status, err := e.Store.PortalSearchStatus(t.Context(), f.Command.TokenID, f.Command.ProfileID, f.Command.RequestKey, e.Now)
	if err != nil || status.Status != "DONE" || status.Found != 1 {
		t.Fatalf("status=%+v %v", status, err)
	}
	var merged sql.NullString
	var description, findID string
	if err := e.DB.QueryRow(`SELECT id,"mergedIntoId" FROM "Posting" WHERE source='FREEHIRE'`).Scan(&findID, &merged); err != nil {
		t.Fatal(err)
	}
	if !merged.Valid || merged.String != "existing-complete" {
		t.Fatalf("not merged = %+v", merged)
	}
	if err := e.DB.QueryRow(`SELECT description FROM "Posting" WHERE id='existing-complete'`).Scan(&description); err != nil {
		t.Fatal(err)
	}
	if description != "This is a complete source description that must not be replaced by a shorter preview." {
		t.Fatal(description)
	}
	if err := e.DB.QueryRow(scoreBinder(`SELECT "searchId" FROM "PostingFind" WHERE "postingId"=?`), merged.String).Scan(&findID); err != nil {
		t.Fatal(err)
	}
	var stateJSON []byte
	if err := e.DB.QueryRow(`SELECT portals FROM "PostingSearch"`).Scan(&stateJSON); err != nil {
		t.Fatal(err)
	}
	var states []jobsearch.PortalState
	if err := json.Unmarshal(stateJSON, &states); err != nil || len(states) != 1 || states[0].Employers != 1 {
		t.Fatalf("employer exclusion not recorded: %s", stateJSON)
	}
}

func TestPortalFailureAndLegacyNonAdoption(t *testing.T) {
	e, f := storetest.SeedPortal(t)
	if _, err := e.Store.StartPortalSearch(t.Context(), f.Command, e.Now); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.Store.ClaimPortalSearch(t.Context(), portalID(t, e)); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.RecoverPortalJobs(t.Context()); err != nil {
		t.Fatal(err)
	}
	status, err := e.Store.PortalSearchStatus(t.Context(), f.Command.TokenID, f.Command.ProfileID, f.Command.RequestKey, e.Now)
	if err != nil || status.Status != "FAILED" {
		t.Fatalf("failure = %+v %v", status, err)
	}
	e.Exec(`INSERT INTO "Job" (id,type,key,status,input,"createdAt","updatedAt") VALUES ('legacy-portal','portal-search','legacy','RUNNING','{}',?,?)`, e.Now, e.Now)
	if err := e.Store.RecoverPortalJobs(t.Context()); err != nil {
		t.Fatal(err)
	}
	var legacy string
	if err := e.DB.QueryRow(`SELECT status FROM "Job" WHERE id='legacy-portal'`).Scan(&legacy); err != nil || legacy != "RUNNING" {
		t.Fatalf("legacy adopted: %s %v", legacy, err)
	}
}
