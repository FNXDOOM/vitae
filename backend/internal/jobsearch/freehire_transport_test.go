package jobsearch

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFreehireHostAndBodyGuards(t *testing.T) {
	base := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"data":[],"meta":{"total":0}}`)) }))
	defer base.Close()
	value, err := FreehireBase(func(name string) string {
		if name == "DOSSIER_JOBS_TEST_BASE_URL" {
			return base.URL
		}
		return ""
	})
	if err != nil || value != base.URL+"/freehire" {
		t.Fatalf("base=%q err=%v", value, err)
	}
	if _, err := FreehireBase(func(name string) string {
		if name == "DOSSIER_FREEHIRE_URL" {
			return "http://169.254.169.254"
		}
		return ""
	}); err == nil {
		t.Fatal("private link-local endpoint configured without a controlled harness")
	}
	if _, err := FreehireBase(func(name string) string {
		if name == "DOSSIER_FREEHIRE_URL" {
			return "https://user:password@freehire.example"
		}
		return ""
	}); err == nil {
		t.Fatal("userinfo host accepted")
	}

	var contacted atomic.Int32
	outside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { contacted.Add(1) }))
	defer outside.Close()
	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, outside.URL+"/private", http.StatusFound)
	}))
	defer redirect.Close()
	client := freehireFixture(t, redirect.URL)
	_, redirectErr := client.Search(t.Context(), DefaultQueryWithCountry())
	if internal, ok := redirectErr.(*ProviderError); !ok || internal.Problem != "changed" {
		t.Fatalf("redirect classification = %v", redirectErr)
	}
	if contacted.Load() != 0 {
		t.Fatal("outside redirect caused a network request")
	}

	large := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("x", freehireMaxBody+1)))
	}))
	defer large.Close()
	client = freehireFixture(t, large.URL)
	if _, err := client.Search(t.Context(), DefaultQueryWithCountry()); err == nil {
		t.Fatal("oversized response accepted")
	}
}

func TestPayRoundingAndPaginationDefaults(t *testing.T) {
	if allowedFreehireHost(&url.URL{Scheme: "http", Host: "example.org"}, &url.URL{Scheme: "https", Host: "example.org"}) {
		t.Fatal("HTTPS downgrade redirect allowed")
	}
	if !allowedFreehireHost(&url.URL{Scheme: "https", Host: "example.org"}, &url.URL{Scheme: "https", Host: "example.org"}) {
		t.Fatal("normal same-host redirect blocked")
	}
	pay := makePay(6500.5, 7500.5, "USD", "month")
	if pay == nil || pay.Min == nil || *pay.Min != 78006 || pay.Max == nil || *pay.Max != 90006 {
		t.Fatalf("numeric pay = %+v", pay)
	}
	if makePay(1, 1, "USD", "unknown") != nil {
		t.Fatal("unknown period was assumed to be a year")
	}
	if _, err := decodeFreehire([]byte(`{"data":[]} {}`)); err == nil {
		t.Fatal("trailing JSON accepted")
	}
}
