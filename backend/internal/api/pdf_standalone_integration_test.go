//go:build integration

package api

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	pdfrenderer "github.com/FNXDOOM/vitae/backend/internal/pdf"
)

func TestStandalonePDFEndpoint(t *testing.T) {
	executable := os.Getenv("DOSSIER_TEST_CHROMIUM")
	if executable == "" {
		t.Skip("set DOSSIER_TEST_CHROMIUM for independent PDF verification")
	}
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	renderer, err := pdfrenderer.NewChromium(executable, 25*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := WithPDFHTMLRenderer(renderer.Render)(e.server); err != nil {
		t.Fatal(err)
	}
	e.server.config.PDFRead = true
	raw := e.issueToken(t, false)
	req := pdfRequest(t, e)
	path := fmt.Sprintf("/api/mobile/v1/applications/%s/documents/%s/pdf?profileId=%s&revision=%s",
		req.ApplicationID, req.Kind, req.ProfileID, url.QueryEscape(req.Revision.Format(time.RFC3339Nano)))
	for _, override := range []struct{ key, value string }{{"themeId", req.Style.ThemeID}, {"headFont", req.Style.HeadFont}, {"bodyFont", req.Style.BodyFont}} {
		if override.value != "" {
			path += "&" + override.key + "=" + url.QueryEscape(override.value)
		}
	}
	response := e.request(t, "GET", path, nil, bearer(raw))
	if response.Code != 200 || response.Header().Get("Content-Type") != "application/pdf" || response.Header().Get("Content-Disposition") == "" {
		t.Fatalf("PDF response: %d %s %s", response.Code, response.Header(), response.Body.String())
	}
	body := response.Body.Bytes()
	if !bytes.HasPrefix(body, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(body), []byte("%%EOF")) {
		t.Fatalf("invalid PDF: %d bytes", len(body))
	}
	if !bytes.Contains(body, []byte("Lora")) || !bytes.Contains(body, []byte("Manrope")) {
		t.Fatal("temporary embedded fonts missing from output")
	}
	capabilities := decodeBody[sessionResponse](t, e.request(t, "GET", "/api/mobile/v1/session", nil, bearer(raw))).Capabilities
	if !capabilities["pdf.export"] {
		t.Fatal("configured renderer did not advertise export")
	}
	badProfile := path
	badProfile = strings.Replace(badProfile, "profileId=profile-1", "profileId=profile-2", 1)
	if got := e.request(t, "GET", badProfile, nil, bearer(raw)); got.Code != 404 {
		t.Fatalf("wrong profile: %d", got.Code)
	}
	if err := WithPDFHTMLRenderer(func(context.Context, []byte) ([]byte, error) { return []byte("partial"), pdfrenderer.ErrPDFTooLarge })(e.server); err != nil {
		t.Fatal(err)
	}
	if got := e.request(t, "GET", path, nil, bearer(raw)); got.Code != 413 || bytes.Contains(got.Body.Bytes(), []byte("partial")) {
		t.Fatalf("oversized PDF status=%d", got.Code)
	}
}

var mediaBoxPattern = regexp.MustCompile(`/MediaBox\s*\[\s*0(?:\.0)?\s+0(?:\.0)?\s+([0-9.]+)\s+([0-9.]+)\s*\]`)

func requirePDFPage(t *testing.T, body []byte, width, height float64) {
	t.Helper()
	match := mediaBoxPattern.FindSubmatch(body)
	if len(match) != 3 {
		t.Fatal("PDF media box missing")
	}
	w, wErr := strconv.ParseFloat(string(match[1]), 64)
	h, hErr := strconv.ParseFloat(string(match[2]), 64)
	// Chromium floors CSS millimetres onto its device-pixel grid (0.75 pt at
	// 96 DPI). Keep the tolerance below one CSS pixel and far below a paper change.
	if wErr != nil || hErr != nil || w < width-0.5 || w > width+0.5 || h < height-0.5 || h > height+0.5 {
		t.Fatalf("page size = %g x %g, want %g x %g", w, h, width, height)
	}
}

func TestStandalonePDFAllBuiltInsAndPaper(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_PDF_ALL_THEMES") != "1" {
		t.Skip("set DOSSIER_TEST_PDF_ALL_THEMES=1 for the full renderer matrix")
	}
	executable := os.Getenv("DOSSIER_TEST_CHROMIUM")
	if executable == "" {
		t.Skip("set DOSSIER_TEST_CHROMIUM for independent PDF verification")
	}
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	renderer, err := pdfrenderer.NewChromium(executable, 25*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := WithPDFHTMLRenderer(renderer.Render)(e.server); err != nil {
		t.Fatal(err)
	}
	e.server.config.PDFRead = true
	raw := e.issueToken(t, false)
	req := pdfRequest(t, e)
	base := fmt.Sprintf("/api/mobile/v1/applications/%s/documents/%s/pdf?profileId=%s&revision=%s",
		req.ApplicationID, req.Kind, req.ProfileID, url.QueryEscape(req.Revision.Format(time.RFC3339Nano)))
	for _, theme := range []string{"editorial", "classic", "modern", "minimal", "technical", "ledger", "signal", "studio", "chronicle", "folio", "console", "atlas", "poster", "halo", "spine", "sorbet"} {
		response := e.request(t, "GET", base+"&themeId="+theme, nil, bearer(raw))
		if response.Code != 200 || !bytes.HasPrefix(response.Body.Bytes(), []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(response.Body.Bytes()), []byte("%%EOF")) {
			t.Fatalf("%s: status %d, PDF bytes %d", theme, response.Code, response.Body.Len())
		}
	}
	for _, paper := range []struct {
		value         string
		width, height float64
	}{{"A4", 595.28, 841.89}, {"LETTER", 612, 792}} {
		e.database.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('paper',?,?)
			ON CONFLICT("key") DO UPDATE SET value=excluded.value,"updatedAt"=excluded."updatedAt"`, paper.value, decisionStamp)
		response := e.request(t, "GET", base, nil, bearer(raw))
		if response.Code != 200 {
			t.Fatalf("%s: status %d: %s", paper.value, response.Code, response.Body.String())
		}
		requirePDFPage(t, response.Body.Bytes(), paper.width, paper.height)
	}
}
