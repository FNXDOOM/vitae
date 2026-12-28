package jobsearch

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func syntheticFreehire(t *testing.T) (*httptest.Server, *http.Request) {
	t.Helper()
	var request http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/agent/jobs/search" {
			http.NotFound(w, r)
			return
		}
		copy := r.Clone(r.Context())
		request = *copy
		items := []map[string]any{
			{"public_slug": "alpha", "title": "Backend engineer", "company": "Northwind", "location": "Berlin", "work_mode": "hybrid", "description": "Build reliable systems.", "posted_at": "2026-12-27T12:00:00.123456Z", "url": "", "apply_url": "https://careers.example/alpha", "source": "Greenhouse"},
			{"public_slug": "alpha", "title": "duplicate answer id", "company": "Elsewhere", "description": "No second copy"},
			{"public_slug": "beta", "title": "Remote Go engineer", "company": "Ledgerly", "work_mode": "remote", "description": "Work on backend systems.", "enrichment": map[string]any{"salary_min": "6000", "salary_max": 8000, "salary_currency": "EUR", "salary_period": "month"}},
			{"title": "missing an id never creates a row"},
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": items, "meta": map[string]any{"total": 24}})
	}))
	t.Cleanup(server.Close)
	return server, &request
}
func freehireFixture(t *testing.T, url string) *FreehireClient {
	t.Helper()
	client, err := NewFreehire(url)
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func TestFreehireActualHTTPRequestAndTypedPage(t *testing.T) {
	server, request := syntheticFreehire(t)
	client := freehireFixture(t, server.URL)
	query := DefaultQuery()
	query.Keywords = "Go engineer"
	query.Place = "Berlin"
	query.Country = "de"
	query.RemoteOnly = true
	query.PostedWithin = "week"
	page, err := client.Search(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	if request.Header.Get("Authorization") != "" {
		t.Fatal("a credential appeared in FREEHIRE request")
	}
	if request.URL.Query().Get("q") != "Go engineer in Berlin" || request.URL.Query().Get("countries") != "DE" || request.URL.Query().Get("work_mode") != "remote" || request.URL.Query().Get("posted_within_days") != "7" || request.URL.Query().Get("limit") != "20" || request.URL.Query().Get("offset") != "0" {
		t.Fatalf("request parameters: %s", request.URL.String())
	}
	if _, present := request.URL.Query()["radiusKm"]; present {
		t.Fatal("radius sent to a provider without a radius filter")
	}
	if page.Next == nil || *page.Next != "offset:20" {
		t.Fatal(page.Next)
	}
	if len(page.Postings) != 2 {
		t.Fatalf("postings=%d", len(page.Postings))
	}
	first := page.Postings[0]
	if first.ExternalID != "alpha" || !first.Complete || first.Remote != nil || first.URL != "https://careers.example/alpha" || first.PostedAt == nil || first.PostedAt.Nanosecond() != 123000000 {
		t.Fatalf("first = %+v", first)
	}
	if !strings.Contains(page.Postings[1].Salary, "EUR 6,000–8,000 a month") {
		t.Fatal(page.Postings[1].Salary)
	}
	if page.Postings[1].Pay == nil || page.Postings[1].Pay.Min == nil || *page.Postings[1].Pay.Min != 72000 {
		t.Fatalf("numeric pay = %+v", page.Postings[1].Pay)
	}
	query.Place = ""
	if _, err := client.Search(t.Context(), query); err != nil {
		t.Fatal(err)
	}
	if request.URL.Query().Get("q") != "Go engineer" {
		t.Fatal(request.URL.Query().Get("q"))
	}
}

func TestFreehirePageBounds(t *testing.T) {
	server, req := syntheticFreehire(t)
	client := freehireFixture(t, server.URL)
	p, err := client.SearchPage(t.Context(), DefaultQueryWithCountry(), 20)
	if err != nil || p.Next != nil || req.URL.Query().Get("offset") != "20" {
		t.Fatalf("second page: %+v %v", p, err)
	}
	for _, bad := range []string{"offset:0", "offset:0020", "offset:-20", "offset:21", "offset:10000", "20", "https://example.invalid"} {
		if _, ok := FreehireOffset(bad); ok {
			t.Fatal("accepted", bad)
		}
	}
	for _, offset := range []int{9960, 9980} {
		p, err := decodeFreehirePage([]byte(`{"data":[],"meta":{"total":50000}}`), offset)
		if err != nil || offset == 9960 && (p.Next == nil || *p.Next != "offset:9980") || offset == 9980 && p.Next != nil {
			t.Fatalf("offset %d: %v %v", offset, p.Next, err)
		}
	}
	if _, err := decodeFreehirePage([]byte(`{"data":[],"meta":{"offset":0}}`), 20); err == nil {
		t.Fatal("previous page accepted")
	}
}

func TestFreehireErrorsAndPaginationGuards(t *testing.T) {
	body := "["
	for i := 0; i < FirstPageLimit; i++ {
		if i > 0 {
			body += ","
		}
		body += `{"public_slug":"` + strconv.Itoa(i) + `"}`
	}
	body += "]"
	page, err := decodeFreehire([]byte(`{"data":` + body + `,"meta":{"total":"unknown"}}`))
	if err != nil || page.Next == nil || *page.Next != "offset:20" {
		t.Fatalf("full page continuation = %+v %v", page.Next, err)
	}
	for _, raw := range []string{`{"data":null}`, `not json`, `{"data":[]}`} {
		page, err := decodeFreehire([]byte(raw))
		if raw == `{"data":[]}` {
			if err != nil || len(page.Postings) != 0 {
				t.Fatalf("missing data accepted: %s", raw)
			}
			continue
		}
		if err == nil {
			t.Fatalf("malformed answer accepted: %s", raw)
		}
	}
	var nextResponse atomic.Int32
	nextResponse.Store(429)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		status := int(nextResponse.Load())
		nextResponse.Store(503)
		w.WriteHeader(status)
	}))
	defer server.Close()
	client := freehireFixture(t, server.URL)
	_, err = client.Search(t.Context(), DefaultQueryWithCountry())
	if internal, ok := err.(*ProviderError); !ok || internal.Problem != "quota" {
		t.Fatalf("quota = %v", err)
	}
	nextResponse.Store(503)
	_, err = client.Search(t.Context(), DefaultQueryWithCountry())
	if internal, ok := err.(*ProviderError); !ok || internal.Problem != "unavailable" {
		t.Fatalf("server failure = %v", err)
	}
}
func DefaultQueryWithCountry() Query {
	q := DefaultQuery()
	q.Keywords = "engineer"
	q.Country = "nl"
	return q
}
