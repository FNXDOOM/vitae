//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/jobs"
	"github.com/FNXDOOM/vitae/backend/internal/jobsearch"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestStandalonePortalCompletesAndReplaysAfterCancellation(t *testing.T) {
	e := standaloneAPI(t)
	fixture := storetest.SeedPortalInto(t, e.database)
	begun := make(chan struct{}, 1)
	release := make(chan struct{})
	var completions atomic.Int32
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/agent/jobs/search" || r.Method != http.MethodGet {
			w.WriteHeader(400)
			return
		}
		if r.Header.Get("Authorization") != "" {
			t.Error("unexpected credential in FREEHIRE request")
		}
		call := completions.Add(1)
		if call == 2 {
			if r.URL.Query().Get("offset") != "20" {
				t.Error("wrong continuation offset")
			}
			_, _ = io.WriteString(w, `{"data":[{"public_slug":"second","title":"Editor","company":"Publisher","description":"Edit books."}],"meta":{"offset":20,"total":21}}`)
			return
		}
		if call != 1 || r.URL.Query().Get("offset") != "0" {
			t.Error("unexpected portal request")
			w.WriteHeader(400)
			return
		}
		begun <- struct{}{}
		select {
		case <-release:
		case <-time.After(10 * time.Second):
			w.WriteHeader(503)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{map[string]any{"public_slug": "http-result", "title": "Backend engineer", "company": "Northwind", "location": "Berlin", "work_mode": "hybrid", "description": "A real full posting."}}, "meta": map[string]any{"total": 21}})
	}))
	defer provider.Close()
	client, err := jobsearch.NewFreehire(provider.URL)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := jobs.NewPortalWorker(e.database.Store, client)
	if err != nil {
		t.Fatal(err)
	}
	e.server.config.Positions = true
	e.server.config.PositionSearch = true
	e.server.config.PositionStatus = true
	e.server.config.GoPortalWorker = true
	e.server.config.PortalPages = true
	if err := WithPortalWorker(t.Context(), worker)(e.server); err != nil {
		t.Fatal(err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := worker.Stop(ctx); err != nil {
			t.Error(err)
		}
	}()
	token := e.issueWorkerToken(t)
	identity, err := e.database.Store.VerifyPersonalToken(t.Context(), auth.HashToken(token), e.auth.Fingerprint(), e.database.Now)
	if err != nil {
		t.Fatal(err)
	}
	fixture.Command.TokenID = identity.ID
	body, _ := json.Marshal(map[string]any{"keywords": fixture.Query.Keywords, "place": fixture.Query.Place, "country": fixture.Query.Country, "remoteOnly": fixture.Query.RemoteOnly})
	path := "/api/mobile/v1/positions/search?profileId=" + fixture.Command.ProfileID
	server := httptest.NewTLSServer(e.server)
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL+path, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Idempotency-Key", fixture.Command.RequestKey)
	request.Header.Set("Content-Type", "application/json")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	accepted, err := io.ReadAll(response.Body)
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != 200 {
		t.Fatalf("start=%d %s", response.StatusCode, accepted)
	}
	var result jobsearch.SearchResult
	if err := json.Unmarshal(accepted, &result); err != nil || result.Status != "QUEUED" {
		t.Fatalf("accepted=%s %v", accepted, err)
	}
	select {
	case <-begun:
	case <-time.After(5 * time.Second):
		t.Fatal("portal was not requested")
	}
	cancel()
	close(release)
	for attempt := 0; attempt < 200; attempt++ {
		reply := e.request(t, http.MethodGet, path, nil, map[string]string{"Authorization": "Bearer " + token, "Idempotency-Key": fixture.Command.RequestKey})
		if reply.Code == 200 && decodeBody[domain.SearchStatus](t, reply).Status == "DONE" {
			break
		}
		if attempt == 199 {
			t.Fatalf("search not completed: %s", reply.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	replay := e.request(t, http.MethodPost, path, string(body), map[string]string{"Authorization": "Bearer " + token, "Idempotency-Key": fixture.Command.RequestKey, "Content-Type": "application/json"})
	if replay.Code != 200 || replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay=%d %s", replay.Code, replay.Body.String())
	}
	if first := decodeBody[jobsearch.SearchResult](t, replay); first.Found != 1 || !first.More || completions.Load() != 1 {
		t.Fatalf("result=%s", replay.Body.String())
	}
	headers := bearer(token)
	headers["Idempotency-Key"] = "continuation-request"
	more := map[string]any{"previousRequestKey": fixture.Command.RequestKey}
	for _, invalid := range []string{
		`{"keywords":"a","country":"de","previousRequestKey":null}`,
		`{"Keywords":"a","country":"de"}`,
		`{"keywords":"a","\u006beywords":"b","country":"de"}`,
		`{"keywords":"a","country":"de","remoteOnly":null}`,
		`{"keywords":"a","country":"de","offset":20}`,
	} {
		if r := e.request(t, "POST", path, invalid, headers); r.Code != 400 {
			t.Fatalf("invalid search %s: %d", invalid, r.Code)
		}
	}
	for _, field := range []string{"keywords", "place", "country", "remoteOnly"} {
		if r := e.request(t, "POST", path, map[string]any{"previousRequestKey": fixture.Command.RequestKey, field: nil}, headers); r.Code != 400 {
			t.Fatalf("mixed null %s: %d", field, r.Code)
		}
	}
	if r := e.request(t, "POST", path, map[string]any{"previousRequestKey": fixture.Command.RequestKey, "keywords": "new"}, headers); r.Code < 400 || r.Code >= 500 {
		t.Fatalf("mixed request: %d", r.Code)
	}
	if r := e.request(t, "POST", path, more, headers); r.Code != 200 {
		t.Fatalf("continue: %d %s", r.Code, r.Body.String())
	}
	for attempt := 0; attempt < 200; attempt++ {
		r := e.request(t, "GET", path, nil, headers)
		if r.Code == 200 {
			if status := decodeBody[domain.SearchStatus](t, r); status.Status == "DONE" && !status.More && status.Found == 2 {
				break
			}
		}
		if attempt == 199 {
			t.Fatalf("second page: %d %s", r.Code, r.Body.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if r := e.request(t, "POST", path, more, headers); r.Code != 200 || r.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatal("page replay", r.Code)
	}
	e.database.Exec(`UPDATE "PersonalToken" SET "readOnly"=true WHERE id=?`, identity.ID)
	headers["Idempotency-Key"] = fixture.Command.RequestKey
	if r := e.request(t, "GET", path, nil, headers); r.Code != 200 || decodeBody[domain.SearchStatus](t, r).More {
		t.Fatal("read-only page offered", r.Code)
	}
	headers["Idempotency-Key"] = "readonly-search-request"
	if res := e.request(t, "POST", path, string(body), headers); res.Code != 403 {
		t.Fatalf("enabled search POST for read-only pairing: %d", res.Code)
	}
	if completions.Load() != 2 {
		t.Fatalf("provider calls=%d", completions.Load())
	}
	var posted int
	if err := e.database.DB.QueryRow(testSQLParam(`SELECT count(*) FROM "Posting" WHERE source='FREEHIRE'`)).Scan(&posted); err != nil || posted != 2 {
		t.Fatalf("posting rows=%d %v", posted, err)
	}
}
