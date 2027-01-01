package notification

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

// tlsFixture is a throwaway CA and a loopback server certificate it signed.
type tlsFixture struct {
	pool *x509.CertPool
	cert tls.Certificate
}

func newTLSFixture(t *testing.T) tlsFixture {
	t.Helper()
	now := time.Now()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Dossier Fixture CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageDigitalSignature,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	leafTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "localhost"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"localhost"},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return tlsFixture{pool: pool, cert: tls.Certificate{Certificate: [][]byte{leafDER}, PrivateKey: leafKey}}
}

// fixtureSender trusts only the fixture CA.
func fixtureSender(fix tlsFixture) Sender {
	return Sender{TLSConfig: &tls.Config{RootCAs: fix.pool}}
}

func startTLSServer(t *testing.T, fix tlsFixture, handler http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{fix.cert}}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv
}

type httpCapture struct {
	method string
	path   string
	header http.Header
	body   string
}

func captureTLSServer(t *testing.T, fix tlsFixture, replies ...string) (*httptest.Server, chan httpCapture) {
	t.Helper()
	got := make(chan httpCapture, 8)
	var calls atomic.Int32
	srv := startTLSServer(t, fix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- httpCapture{method: r.Method, path: r.URL.Path, header: r.Header.Clone(), body: string(body)}
		n := int(calls.Add(1)) - 1
		if n >= len(replies) {
			n = len(replies) - 1
		}
		if len(replies) > 0 && replies[n] != "" {
			code, _ := strconv.Atoi(replies[n])
			w.WriteHeader(code)
		}
	}))
	return srv, got
}

func ptr(s string) *string { return &s }

func TestStatusValues(t *testing.T) {
	if StatusSent != "SENT" || StatusFailed != "FAILED" || StatusUnknown != "UNKNOWN" {
		t.Fatalf("status values = %q %q %q", StatusSent, StatusFailed, StatusUnknown)
	}
}

func TestWebhookSignedDelivery(t *testing.T) {
	fix := newTLSFixture(t)
	srv, got := captureTLSServer(t, fix, "204")
	const secret = "fixture-webhook-secret"
	msg := Message{
		Event: "agent.run.finished",
		Title: `A <b>& "quoted" 書`,
		Text:  "line1\nline2 & <x>",
		Link:  ptr("https://app.example/jobs/1?a=1&b=2"),
		At:    "2026-03-04T07:06:07+02:00",
		Data:  map[string]bool{"job.failed": false, "agent.run.finished": true},
	}

	before := time.Now().Unix()
	status := fixtureSender(fix).Send(context.Background(), Target{Kind: "WEBHOOK", URL: srv.URL + "/hook", Secret: secret}, msg)
	after := time.Now().Unix()
	if status != StatusSent {
		t.Fatalf("Send = %q, want SENT", status)
	}

	capture := <-got
	if capture.method != http.MethodPost || capture.path != "/hook" {
		t.Fatalf("request = %s %s", capture.method, capture.path)
	}
	const wantBody = `{"event":"agent.run.finished","title":"A <b>& \"quoted\" 書","text":"line1\nline2 & <x>","link":"https://app.example/jobs/1?a=1&b=2","at":"2026-03-04T05:06:07.000Z","data":{"agent.run.finished":true,"job.failed":false}}`
	if capture.body != wantBody {
		t.Fatalf("body  = %s\nwant  = %s", capture.body, wantBody)
	}
	if v := capture.header.Get("Content-Type"); v != "application/json" {
		t.Errorf("Content-Type = %q", v)
	}
	if v := capture.header.Get("User-Agent"); v != userAgent {
		t.Errorf("User-Agent = %q", v)
	}
	if v := capture.header.Get("X-Dossier-Event"); v != msg.Event {
		t.Errorf("X-Dossier-Event = %q", v)
	}

	signature := capture.header.Get("X-Dossier-Signature")
	match := regexp.MustCompile(`^t=([0-9]+),v1=([0-9a-f]{64})$`).FindStringSubmatch(signature)
	if match == nil {
		t.Fatalf("signature header = %q", signature)
	}
	seconds, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil || seconds < before || seconds > after {
		t.Fatalf("signature timestamp %d outside [%d, %d]", seconds, before, after)
	}
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.%s", seconds, capture.body)
	if want := hex.EncodeToString(mac.Sum(nil)); match[2] != want {
		t.Fatalf("signature v1 = %s, want %s", match[2], want)
	}
}

func TestWebhookWithoutSecretOrData(t *testing.T) {
	fix := newTLSFixture(t)
	srv, got := captureTLSServer(t, fix, "200")
	msg := Message{Event: "test", Title: "t", Text: "x", At: "2026-01-02T03:04:05Z"}
	status := fixtureSender(fix).Send(context.Background(), Target{Kind: "WEBHOOK", URL: srv.URL}, msg)
	if status != StatusSent {
		t.Fatalf("Send = %q, want SENT", status)
	}
	capture := <-got
	const wantBody = `{"event":"test","title":"t","text":"x","link":null,"at":"2026-01-02T03:04:05.000Z","data":{}}`
	if capture.body != wantBody {
		t.Fatalf("body = %s, want %s", capture.body, wantBody)
	}
	if values := capture.header.Values("X-Dossier-Signature"); len(values) != 0 {
		t.Errorf("unexpected signature header %q", values)
	}
}

func TestWebhookEmptyAtUsesSendTime(t *testing.T) {
	fix := newTLSFixture(t)
	srv, got := captureTLSServer(t, fix, "200")
	before := time.Now()
	status := fixtureSender(fix).Send(context.Background(), Target{Kind: "WEBHOOK", URL: srv.URL}, Message{Event: "test", Title: "t", Text: "x"})
	after := time.Now()
	if status != StatusSent {
		t.Fatalf("Send = %q, want SENT", status)
	}
	capture := <-got
	var payload struct {
		At string `json:"at"`
	}
	if err := json.Unmarshal([]byte(capture.body), &payload); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}
	at, err := time.Parse(atLayout, payload.At)
	if err != nil {
		t.Fatalf("at = %q is not UTC RFC3339 with milliseconds: %v", payload.At, err)
	}
	if at.Before(before.Add(-time.Second)) || at.After(after.Add(time.Second)) {
		t.Fatalf("at = %s is not the send time", payload.At)
	}
}

func TestNormalizeAt(t *testing.T) {
	now := time.Date(2026, 5, 6, 7, 8, 9, 0, time.UTC)
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"", "2026-05-06T07:08:09.000Z", true},
		{"2026-03-04T05:06:07Z", "2026-03-04T05:06:07.000Z", true},
		{"2026-03-04T07:06:07.98+02:00", "2026-03-04T05:06:07.980Z", true},
		{"2026-03-04T05:06:07.123456Z", "2026-03-04T05:06:07.123Z", true},
		{"2026-03-04 05:06:07", "", false},
		{"tomorrow", "", false},
	}
	for _, tc := range cases {
		got, ok := normalizeAt(tc.in, now)
		if ok != tc.ok || got != tc.want {
			t.Errorf("normalizeAt(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

func TestHTTPOutcomes(t *testing.T) {
	fix := newTLSFixture(t)
	cases := []struct {
		name     string
		status   int
		redirect bool
		want     string
	}{
		{"ok 200", http.StatusOK, false, StatusSent},
		{"ok 204", http.StatusNoContent, false, StatusSent},
		{"bad request", http.StatusBadRequest, false, StatusFailed},
		{"unauthorized", http.StatusUnauthorized, false, StatusFailed},
		{"forbidden", http.StatusForbidden, false, StatusFailed},
		{"not found", http.StatusNotFound, false, StatusFailed},
		{"rate limited", http.StatusTooManyRequests, false, StatusFailed},
		{"server error", http.StatusInternalServerError, false, StatusUnknown},
		{"unavailable", http.StatusServiceUnavailable, false, StatusUnknown},
		{"request timeout", http.StatusRequestTimeout, false, StatusUnknown},
		{"redirect not followed", http.StatusFound, true, StatusFailed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var hits atomic.Int32
			srv := startTLSServer(t, fix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				if tc.redirect {
					w.Header().Set("Location", "/next")
				}
				w.WriteHeader(tc.status)
			}))
			status := fixtureSender(fix).Send(context.Background(), Target{Kind: "WEBHOOK", URL: srv.URL + "/hook"}, Message{Event: "test", Title: "t", Text: "x"})
			if status != tc.want {
				t.Fatalf("Send = %q, want %q", status, tc.want)
			}
			if got := hits.Load(); got != 1 {
				t.Fatalf("server saw %d requests, want 1", got)
			}
		})
	}
}

func TestHTTPSVerificationIsMandatory(t *testing.T) {
	fix := newTLSFixture(t)
	var hits atomic.Int32
	srv := startTLSServer(t, fix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	msg := Message{Event: "test", Title: "t", Text: "x"}
	senders := map[string]Sender{
		"zero value uses system roots":     {},
		"insecure flag is ignored":         {TLSConfig: &tls.Config{InsecureSkipVerify: true}},
		"unrelated CA pool is not trusted": {TLSConfig: &tls.Config{RootCAs: x509.NewCertPool()}},
	}
	for name, sender := range senders {
		if got := sender.Send(context.Background(), Target{Kind: "WEBHOOK", URL: srv.URL}, msg); got != StatusFailed {
			t.Errorf("%s: Send = %q, want FAILED", name, got)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("server handled %d requests despite failed verification", hits.Load())
	}
}

func TestPlainHTTPURLsAreNeverContacted(t *testing.T) {
	fix := newTLSFixture(t)
	var hits atomic.Int32
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer plain.Close()
	msg := Message{Event: "test", Title: "t", Text: "x"}
	targets := []Target{
		{Kind: "WEBHOOK", URL: plain.URL + "/hook"},
		{Kind: "WEBHOOK", URL: "ftp://example.test/hook"},
		{Kind: "NTFY", URL: plain.URL, Topic: "topic-1"},
	}
	for _, target := range targets {
		if got := fixtureSender(fix).Send(context.Background(), target, msg); got != StatusFailed {
			t.Errorf("%s %s: Send = %q, want FAILED", target.Kind, target.URL, got)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("plain HTTP server handled %d requests", hits.Load())
	}
}

func TestHTTPAmbiguousOutcomes(t *testing.T) {
	fix := newTLSFixture(t)
	msg := Message{Event: "test", Title: "t", Text: "x"}

	t.Run("timeout after request was written", func(t *testing.T) {
		release := make(chan struct{})
		srv := startTLSServer(t, fix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			<-release
			w.WriteHeader(http.StatusNoContent)
		}))
		t.Cleanup(func() { close(release) })
		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()
		if got := fixtureSender(fix).Send(ctx, Target{Kind: "WEBHOOK", URL: srv.URL}, msg); got != StatusUnknown {
			t.Fatalf("Send = %q, want UNKNOWN", got)
		}
	})

	t.Run("connection dropped without response", func(t *testing.T) {
		srv := startTLSServer(t, fix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				conn.Close()
			}
		}))
		if got := fixtureSender(fix).Send(context.Background(), Target{Kind: "WEBHOOK", URL: srv.URL}, msg); got != StatusUnknown {
			t.Fatalf("Send = %q, want UNKNOWN", got)
		}
	})

	t.Run("connection refused is definite", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		ln.Close()
		if got := fixtureSender(fix).Send(context.Background(), Target{Kind: "WEBHOOK", URL: "https://" + addr + "/hook"}, msg); got != StatusFailed {
			t.Fatalf("Send = %q, want FAILED", got)
		}
	})
}

func TestNtfyDelivery(t *testing.T) {
	fix := newTLSFixture(t)
	msg := Message{
		Event: "agent.run.finished",
		Title: "T <x> & y",
		Text:  "M & <n>",
		Link:  ptr("https://app.example/x?a=1&b=2"),
		At:    "2026-03-04T05:06:07Z",
	}

	t.Run("token and link", func(t *testing.T) {
		srv, got := captureTLSServer(t, fix, "200")
		target := Target{Kind: "NTFY", URL: srv.URL + "///", Topic: "topic-1", Secret: "tk_fixture"}
		if status := fixtureSender(fix).Send(context.Background(), target, msg); status != StatusSent {
			t.Fatalf("Send = %q, want SENT", status)
		}
		capture := <-got
		if capture.method != http.MethodPost || capture.path != "/" {
			t.Fatalf("request = %s %s", capture.method, capture.path)
		}
		const wantBody = `{"topic":"topic-1","title":"T <x> & y","message":"M & <n>","click":"https://app.example/x?a=1&b=2"}`
		if capture.body != wantBody {
			t.Fatalf("body = %s, want %s", capture.body, wantBody)
		}
		if v := capture.header.Get("Content-Type"); v != "application/json" {
			t.Errorf("Content-Type = %q", v)
		}
		if v := capture.header.Get("Authorization"); v != "Bearer tk_fixture" {
			t.Errorf("Authorization = %q", v)
		}
	})

	t.Run("no token and no link", func(t *testing.T) {
		srv, got := captureTLSServer(t, fix, "200")
		plain := Message{Event: "test", Title: "T", Text: "M"}
		if status := fixtureSender(fix).Send(context.Background(), Target{Kind: "NTFY", URL: srv.URL, Topic: "topic-1"}, plain); status != StatusSent {
			t.Fatalf("Send = %q, want SENT", status)
		}
		capture := <-got
		if capture.path != "/" {
			t.Fatalf("path = %q, want /", capture.path)
		}
		if values := capture.header.Values("Authorization"); len(values) != 0 {
			t.Errorf("unexpected Authorization header %q", values)
		}
		const wantBody = `{"topic":"topic-1","title":"T","message":"M"}`
		if capture.body != wantBody {
			t.Fatalf("body = %s, want %s", capture.body, wantBody)
		}
	})

	t.Run("rejection", func(t *testing.T) {
		srv, _ := captureTLSServer(t, fix, "401")
		target := Target{Kind: "NTFY", URL: srv.URL, Topic: "topic-1", Secret: "tk_fixture"}
		if status := fixtureSender(fix).Send(context.Background(), target, msg); status != StatusFailed {
			t.Fatalf("Send = %q, want FAILED", status)
		}
	})
}

func TestPreSendFailuresContactNothing(t *testing.T) {
	fix := newTLSFixture(t)
	var hits atomic.Int32
	srv := startTLSServer(t, fix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	cases := []struct {
		name   string
		target Target
		msg    Message
	}{
		{"unknown kind", Target{Kind: "SMS", URL: srv.URL}, Message{Event: "test"}},
		{"lowercase kind", Target{Kind: "webhook", URL: srv.URL}, Message{Event: "test"}},
		{"empty URL", Target{Kind: "WEBHOOK"}, Message{Event: "test"}},
		{"URL without host", Target{Kind: "WEBHOOK", URL: "https:///hook"}, Message{Event: "test"}},
		{"invalid At", Target{Kind: "WEBHOOK", URL: srv.URL}, Message{Event: "test", At: "yesterday"}},
		{"invalid At for ntfy", Target{Kind: "NTFY", URL: srv.URL, Topic: "topic-1"}, Message{Event: "test", At: "yesterday"}},
		{"ntfy without topic", Target{Kind: "NTFY", URL: srv.URL}, Message{Event: "test"}},
		{"event with newline", Target{Kind: "WEBHOOK", URL: srv.URL}, Message{Event: "test\r\nX-Injected: 1"}},
		{"ntfy token with newline", Target{Kind: "NTFY", URL: srv.URL, Topic: "topic-1", Secret: "tk\r\nX-Injected: 1"}, Message{Event: "test"}},
		{"email without host", Target{Kind: "EMAIL", Port: 587, From: "a@example.test", To: "b@example.test"}, Message{Event: "test"}},
		{"email without port", Target{Kind: "EMAIL", Host: "127.0.0.1", From: "a@example.test", To: "b@example.test"}, Message{Event: "test"}},
		{"email without recipient", Target{Kind: "EMAIL", Host: "127.0.0.1", Port: 587, From: "a@example.test"}, Message{Event: "test"}},
		{"email newline in sender", Target{Kind: "EMAIL", Host: "127.0.0.1", Port: 587, From: "a@example.test\r\nBcc: c@example.test", To: "b@example.test"}, Message{Event: "test"}},
		{"email newline in event", Target{Kind: "EMAIL", Host: "127.0.0.1", Port: 587, From: "a@example.test", To: "b@example.test"}, Message{Event: "test\r\nBcc: c@example.test"}},
	}
	for _, tc := range cases {
		if got := fixtureSender(fix).Send(context.Background(), tc.target, tc.msg); got != StatusFailed {
			t.Errorf("%s: Send = %q, want FAILED", tc.name, got)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("server handled %d requests for pre-send failures", hits.Load())
	}
}
