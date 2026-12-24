package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSameOrigin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		method    string
		origin    *string
		fetchSite string
		forwarded string
		trusted   bool
		want      bool
	}{
		{name: "same origin post", method: http.MethodPost, origin: stringPointer("https://dossier.example"), want: true},
		{name: "cross origin", method: http.MethodPost, origin: stringPointer("https://evil.example"), want: false},
		{name: "missing origin post", method: http.MethodPost, want: false},
		{name: "missing origin get", method: http.MethodGet, want: true},
		{name: "same site rejected", method: http.MethodPost, origin: stringPointer("https://dossier.example"), fetchSite: "same-site", want: false},
		{name: "trusted host", method: http.MethodPost, origin: stringPointer("https://public.example"), forwarded: "public.example", trusted: true, want: true},
		{name: "untrusted host", method: http.MethodPost, origin: stringPointer("https://public.example"), forwarded: "public.example"},
		{name: "wrong scheme", method: http.MethodPost, origin: stringPointer("http://dossier.example")},
		{name: "opaque origin", method: http.MethodGet, origin: stringPointer("null"), want: false},
		{name: "empty origin", method: http.MethodGet, origin: stringPointer(""), want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			request := httptest.NewRequest(test.method, "https://dossier.example/api/mobile/v1/test", nil)
			if test.origin != nil {
				request.Header["Origin"] = []string{*test.origin}
			}
			if test.fetchSite != "" {
				request.Header.Set("Sec-Fetch-Site", test.fetchSite)
			}
			if test.forwarded != "" {
				request.Header.Set("X-Forwarded-Host", test.forwarded)
			}
			if got := sameOrigin(request, test.trusted); got != test.want {
				t.Errorf("sameOrigin() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestRateLimiterWindowAndBound(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	limiter := newRateLimiter()
	limiter.now = func() time.Time { return now }
	if !limiter.allow("test", "one", 2, time.Minute) || !limiter.allow("test", "one", 2, time.Minute) {
		t.Fatal("initial requests were limited")
	}
	if limiter.allow("test", "one", 2, time.Minute) {
		t.Error("request above limit was allowed")
	}
	now = now.Add(time.Minute)
	if !limiter.allow("test", "one", 2, time.Minute) {
		t.Error("request after window was limited")
	}
	bounded := newRateLimiter()
	bounded.now = func() time.Time { return now }
	allowed := 0
	for index := 0; index < maximumLimiterEntries+100; index++ {
		if bounded.allow("bound", string(rune(index+1)), 1, time.Hour) {
			allowed++
		}
	}
	if allowed != maximumLimiterEntries {
		t.Errorf("allowed entries = %d, want %d", allowed, maximumLimiterEntries)
	}
}

func stringPointer(value string) *string {
	return &value
}
