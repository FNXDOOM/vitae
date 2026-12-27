//go:build integration

package pdf

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testChromium(t *testing.T) *Chromium {
	t.Helper()
	executable := os.Getenv("DOSSIER_TEST_CHROMIUM")
	if executable == "" {
		t.Skip("set DOSSIER_TEST_CHROMIUM to a controlled Chromium executable")
	}
	renderer, err := NewChromium(executable, 30*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return renderer
}

func TestChromiumRealPDF(t *testing.T) {
	renderer := testChromium(t)
	html := []byte(`<!doctype html><html lang="ar" dir="rtl"><head><meta charset="utf-8"><style>@page{size:A4;margin:20mm}body{font-family:Arial}</style></head><body><h1>مرحبا 東京</h1><p>Selectable PDF text.</p></body></html>`)
	body, err := renderer.Render(t.Context(), html)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(body, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(body), []byte("%%EOF")) {
		t.Fatalf("invalid PDF envelope: %d bytes; head=%q tail=%q", len(body), body[:min(24, len(body))], body[max(0, len(body)-24):])
	}
	if len(body) < 1000 {
		t.Fatalf("empty PDF: %d bytes", len(body))
	}
}

func TestChromiumBlocksDocumentNetwork(t *testing.T) {
	renderer := testChromium(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		_, _ = fmt.Fprint(w, "body{color:red}")
	}))
	defer server.Close()
	html := []byte(fmt.Sprintf(`<!doctype html><html><head><link rel="stylesheet" href="%s/x.css"></head><body><p>Offline</p></body></html>`, server.URL))
	body, err := renderer.Render(t.Context(), html)
	if err != nil && !strings.Contains(err.Error(), "forbidden resource") {
		t.Fatal(err)
	}
	if err == nil && (!bytes.HasPrefix(body, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(body), []byte("%%EOF"))) {
		t.Fatal("render did not return a PDF")
	}
	if calls.Load() != 0 {
		t.Fatalf("document reached external server %d times", calls.Load())
	}
}
