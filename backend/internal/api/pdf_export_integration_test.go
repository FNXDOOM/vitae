//go:build integration

package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

const pdfFixture = "%PDF-1.7\n%%EOF\n"

func pdfRequest(t *testing.T, e *testAPI) store.PDFRequest {
	t.Helper()
	doc, _, _ := resumeState(t, e)
	return store.PDFRequest{TokenID: regenerationIntegrationTokenID(t, e, e.issueToken(t, true)),
		ProfileID: "profile-1", ApplicationID: "app-sent", Kind: doc.Kind, Revision: doc.UpdatedAt,
		Style: store.PDFStyle{ThemeID: "halo", HeadFont: "LORA"}}
}

func TestPDFExportInputs(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	db.Exec(`UPDATE "Document" SET "themeId"='classic' WHERE id='doc-resume'`)
	db.Exec(`UPDATE "Application" SET "followThemeLayout"=NULL WHERE id='app-sent'`)
	db.Exec(`INSERT INTO "ProfileField" ("key",value,"updatedAt") VALUES ('name','Zoë Park',?)`, decisionStamp)
	req := pdfRequest(t, e)
	// This download asks for Halo with a Lora heading, without changing Classic.
	run := func() (store.DocumentRenderContext, string) {
		t.Helper()
		var got store.DocumentRenderContext
		out, err := db.Store.RenderPDF(t.Context(), req, e.server.now, func(_ context.Context, doc store.DocumentRenderContext) ([]byte, error) {
			got = doc
			return []byte(pdfFixture), nil
		})
		if err != nil || string(out.Body) != pdfFixture {
			t.Fatalf("PDF unavailable: %v", err)
		}
		return got, out.ContentDisposition
	}
	got, header := run()
	theme := got.Layout.Theme
	if theme.ID != "halo" || theme.HeadFont != "LORA" || theme.BodyFont != "MANROPE" || !*got.FollowThemeLayout || len(*got.ResumeColumns) != 2 {
		t.Fatalf("temporary style not applied before layout: %s, %s, %s, columns %d", theme.ID, theme.HeadFont, theme.BodyFont, len(*got.ResumeColumns))
	}
	if !strings.Contains(header, `filename="Zoe Park - Forma Studio - Resume.pdf"`) {
		t.Fatal(header)
	}
	db.Exec(`UPDATE "Application" SET "followThemeLayout"=false WHERE id='app-sent'`)
	got, _ = run()
	if *got.FollowThemeLayout || len(*got.ResumeColumns) > 1 {
		t.Fatal("lost explicit single-column preference")
	}
	req.Style = store.PDFStyle{BodyFont: "INTER"}
	got, _ = run()
	if got.Layout.Theme.ID != "classic" || got.Layout.Theme.HeadFont != "GARAMOND" || got.Layout.Theme.BodyFont != "INTER" {
		t.Fatal("saved theme changed")
	}
	req.Style = store.PDFStyle{}
	got, _ = run()
	if got.Layout.Theme.BodyFont != "GARAMOND" {
		t.Fatal("body font persisted")
	}
	// A sent copy keeps its content and paper. A temporary selection may
	// replace its saved theme, and the download name follows the live basics.
	got.Profile.Basics.Name = "At send time"
	got.Layout.Theme.HeadFont = "FRAUNCES"
	frozen, err := json.Marshal(map[string]any{
		"profile": got.Profile, "paper": "LETTER", "dateFormat": "NUMERIC",
		"themes": map[string]any{"RESUME": got.Layout.Theme},
	})
	if err != nil {
		t.Fatal(err)
	}
	db.Exec(`UPDATE "Application" SET frozen=`+db.JSONPlaceholder()+` WHERE id='app-sent'`, string(frozen))
	req.Style = store.PDFStyle{ThemeID: "poster"}
	got, header = run()
	if got.Layout.Theme.ID != "poster" || got.Layout.Paper != "LETTER" || got.Profile.Basics.Name != "At send time" ||
		!strings.HasPrefix(got.PrintCSS, "@page { size: 215.9mm 279.4mm; margin: 0; }") ||
		!strings.Contains(header, `filename="Zoe Park - Forma Studio - Resume.pdf"`) {
		t.Fatal("temporary theme changed the sent copy or download name")
	}
	req.Style = store.PDFStyle{}
	got, _ = run()
	if got.Layout.Theme.ID != "classic" || got.Layout.Theme.HeadFont != "FRAUNCES" {
		t.Fatal("lost saved sent theme")
	}
	db.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('fileNamePattern','{first}_{doc}_{date}',?)`, decisionStamp)
	req.Kind = domain.DocumentKindCoverLetter
	req.Revision = db.Now.Add(-3 * time.Hour)
	req.Style = store.PDFStyle{ThemeID: "spine"}
	got, header = run()
	if got.Letter == nil || got.Letter.Date != "2026-12-18" || got.ResumeColumns != nil || got.Layout.Theme.ID != "spine" ||
		!strings.Contains(header, `filename="Zoe_Cover letter_2026-12-19.pdf"`) {
		t.Fatal("letter sent and download dates or style incorrect", header)
	}
}

func TestPDFExportBoundaries(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	req := pdfRequest(t, e)
	for _, tc := range []struct {
		name string
		edit func(*store.PDFRequest)
		want error
	}{
		{"wrong profile", func(r *store.PDFRequest) { r.ProfileID = "profile-2" }, store.ErrNotFound},
		{"hidden", func(r *store.PDFRequest) { r.ApplicationID = "app-review" }, store.ErrNotFound},
		{"archived", func(r *store.PDFRequest) { r.ApplicationID = "app-archived" }, store.ErrNotFound},
		{"missing document", func(r *store.PDFRequest) { r.ApplicationID = "app-empty" }, store.ErrNotFound},
		{"revoked", func(r *store.PDFRequest) { r.TokenID = "unknown" }, store.ErrUnauthorized},
		{"email", func(r *store.PDFRequest) { r.Kind = domain.DocumentKindEmail }, store.ErrValidation},
		{"stale", func(r *store.PDFRequest) { r.Revision = db.Now }, store.ErrConflict},
		{"theme syntax", func(r *store.PDFRequest) { r.Style.ThemeID = "invalid.id" }, store.ErrValidation},
		{"absent theme", func(r *store.PDFRequest) { r.Style.ThemeID = "missing" }, store.ErrNotFound},
		{"invalid font", func(r *store.PDFRequest) { r.Style.HeadFont = "lora" }, store.ErrValidation},
		{"invalid body", func(r *store.PDFRequest) { r.Style.BodyFont = "UNKNOWN" }, store.ErrValidation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := req
			tc.edit(&input)
			out, err := db.Store.RenderPDF(t.Context(), input, e.server.now, func(context.Context, store.DocumentRenderContext) ([]byte, error) {
				t.Fatal("renderer received private data")
				return nil, nil
			})
			if !errors.Is(err, tc.want) || out.Body != nil || out.ContentDisposition != "" {
				t.Fatalf("got %v, want %v", err, tc.want)
			}
		})
	}
}

func TestPDFExportRecheck(t *testing.T) {
	for _, tc := range []struct {
		name, sql string
		want      error
	}{
		{"application changed", `UPDATE "Application" SET "updatedAt"='2026-12-20T00:00:00Z' WHERE id='app-sent'`, store.ErrConflict},
		{"document changed", `UPDATE "Document" SET "updatedAt"='2026-12-20T00:00:00Z' WHERE id='doc-resume'`, store.ErrConflict},
		{"document replaced", `UPDATE "Document" SET id='replacement' WHERE id='doc-resume'`, store.ErrConflict},
		{"document deleted", `DELETE FROM "Document" WHERE id='doc-resume'`, store.ErrConflict},
		{"theme changed", `UPDATE "Theme" SET "updatedAt"='2026-12-20T00:00:00Z' WHERE id='older'`, store.ErrConflict},
		{"theme removed", `DELETE FROM "Theme" WHERE id='older'`, store.ErrConflict},
		{"revoked", `DELETE FROM "PersonalToken"`, store.ErrUnauthorized},
		{"expired", "", store.ErrUnauthorized},
		{"truncated", "", store.ErrPDFRender},
		{"oversized", "", store.ErrPDFTooLarge},
		{"failed", "", store.ErrPDFRender},
		{"archived", `UPDATE "Application" SET "archivedAt"="updatedAt" WHERE id='app-sent'`, store.ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := standaloneAPI(t)
			db := e.database
			db.SeedDocuments()
			addTestThemes(db)
			req := pdfRequest(t, e)
			req.Style.ThemeID = "older"
			current := db.Now
			calls := 0
			out, err := db.Store.RenderPDF(t.Context(), req, func() time.Time { return current }, func(context.Context, store.DocumentRenderContext) ([]byte, error) {
				calls++
				if tc.sql != "" {
					db.Exec(tc.sql)
				}
				switch tc.name {
				case "expired":
					current = current.Add(24 * time.Hour)
				case "truncated":
					return []byte("%PDF-"), nil
				case "oversized":
					return make([]byte, (16<<20)+1), nil
				case "failed":
					return []byte(pdfFixture), errors.New("private document text")
				}
				return []byte(pdfFixture), nil
			})
			if calls != 1 || !errors.Is(err, tc.want) || strings.Contains(err.Error(), "private") || out.Body != nil || out.ContentDisposition != "" {
				t.Errorf("calls=%d, got %v, want %v", calls, err, tc.want)
			}
		})
	}
}

func logoutDuringPDF(t *testing.T, e *testAPI, headers map[string]string) {
	t.Helper()
	doc, _, _ := resumeState(t, e)
	req := store.PDFRequest{TokenID: headers[webScopeHeader], ProfileID: "profile-1", ApplicationID: "app-sent", Kind: doc.Kind, Revision: doc.UpdatedAt}
	rendered := false
	out, err := e.database.Store.RenderPDF(t.Context(), req, e.server.now, func(context.Context, store.DocumentRenderContext) ([]byte, error) {
		rendered = true
		if r := e.request(t, "DELETE", "/api/mobile/v1/session", nil, headers); r.Code != 204 {
			t.Fatalf("web logout: %d", r.Code)
		}
		return []byte(pdfFixture), nil
	})
	if !rendered || !errors.Is(err, store.ErrUnauthorized) || out.Body != nil || out.ContentDisposition != "" {
		t.Fatalf("logout during export: %v", err)
	}
}

func TestPDFExportCancellation(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	req := pdfRequest(t, e)
	ctx, cancel := context.WithCancel(t.Context())
	calls := 0
	out, err := e.database.Store.RenderPDF(ctx, req, e.server.now, func(ctx context.Context, _ store.DocumentRenderContext) ([]byte, error) {
		calls++
		cancel()
		<-ctx.Done()
		return []byte(pdfFixture), ctx.Err()
	})
	if calls != 1 || !errors.Is(err, context.Canceled) || out.Body != nil || out.ContentDisposition != "" {
		t.Fatalf("cancelled export: calls %d, error %v", calls, err)
	}
}

// Only the signed bridge renders a real PDF in this comparison.
func comparePDFExport(t *testing.T, h *regenerationMixedHarness, styled regenerationMixedResponse) {
	t.Helper()
	req := store.PDFRequest{TokenID: h.ready.TokenID, ProfileID: h.ready.ProfileID, ApplicationID: h.ready.ApplicationID,
		Kind: domain.DocumentKindResume, Revision: h.mustDocument().UpdatedAt, Style: store.PDFStyle{ThemeID: "proof-test", HeadFont: "LORA", BodyFont: "PLEX_MONO"}}
	out, err := h.database.Store.RenderPDF(t.Context(), req, time.Now, func(_ context.Context, doc store.DocumentRenderContext) ([]byte, error) {
		theme := doc.Layout.Theme
		if theme.ID != req.Style.ThemeID || theme.HeadFont != req.Style.HeadFont || theme.BodyFont != req.Style.BodyFont {
			t.Fatal("style mismatch")
		}
		return styled.body, nil
	})
	if err != nil || !bytes.Equal(out.Body, styled.body) || out.ContentDisposition != styled.header.Get("Content-Disposition") {
		t.Fatalf("download differed from signed response: %v", err)
	}
}
