//go:build integration

package api

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"strconv"
	"strings"
	"testing"
)

func TestStandalonePDFArchive(t *testing.T) {
	e := standaloneAPI(t)
	db := e.database
	db.SeedDocuments()
	db.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-invalid'`)
	db.Exec(`UPDATE "Application" SET company='../North/West' WHERE id='app-sent'`)
	db.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('fileNamePattern','File',?)`, decisionStamp)
	headers := bearer(e.issueToken(t, true))
	const path = "/api/mobile/v1/profile/documents.zip?profileId=profile-1"
	if e.request(t, "GET", path, nil, nil).Code != 404 {
		t.Fatal("archive available by default")
	}
	e.server.config.PDFRead, e.server.config.PDFArchive = true, true
	calls := 0
	var change func()
	if err := WithPDFHTMLRenderer(func(ctx context.Context, html []byte) ([]byte, error) {
		calls++
		if bytes.Contains(html, []byte("Other profile")) {
			t.Fatal("cross-profile render")
		}
		if calls == 2 && change != nil {
			change()
		}
		return []byte(pdfFixture), nil
	})(e.server); err != nil {
		t.Fatal(err)
	}
	get := func(url string, want int) []byte {
		t.Helper()
		calls = 0
		r := e.request(t, "GET", url, nil, headers)
		if r.Code != want {
			t.Fatalf("%s: got %d want %d", url, r.Code, want)
		}
		if want == 200 {
			if r.Header().Get("Content-Type") != "application/zip" ||
				!strings.Contains(r.Header().Get("Content-Disposition"), "dossier-pdfs-") ||
				r.Header().Get("Content-Length") != strconv.Itoa(r.Body.Len()) ||
				r.Header().Get("Cache-Control") != "private, no-store" {
				t.Fatal("archive headers", r.Header())
			}
		} else if r.Header().Get("Content-Disposition") != "" || bytes.Contains(r.Body.Bytes(), []byte("PK")) {
			t.Fatal("partial archive released")
		}
		return r.Body.Bytes()
	}
	get(path+"&profileId=profile-2", 400)
	get(strings.Replace(path, "profile-1", "absent", 1), 404)
	e.server.archiveSlot <- struct{}{}
	get(path, 429)
	<-e.server.archiveSlot
	data := get(path, 200)
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(reader.File) != 2 || calls != 2 {
		t.Fatalf("bad archive: %v calls=%d", err, calls)
	}
	for i, file := range reader.File {
		want := []string{"North West/File.pdf", "North West/File (2).pdf"}[i]
		if file.Name != want || file.Method != zip.Store {
			t.Fatalf("bad entry %q", file.Name)
		}
		src, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(src)
		src.Close()
		if err != nil || string(body) != pdfFixture {
			t.Fatal("changed bytes", err)
		}
	}
	change = func() { db.Exec(`UPDATE "Document" SET "updatedAt"=? WHERE id='doc-resume'`, decisionStamp) }
	get(path, 409)
	change = func() {
		db.Exec(`INSERT INTO "ProfileField" ("key",value,"updatedAt") VALUES ('name','Changed',?)`, decisionStamp)
	}
	get(path, 409)
	change = func() { db.Exec(`UPDATE "Profile" SET headline='New headline' WHERE id='profile-1'`) }
	get(path, 409)
	change = func() { db.Exec(`DELETE FROM "PersonalToken"`) }
	get(path, 401)
}

func TestPDFArchiveCancellation(t *testing.T) {
	e := standaloneAPI(t)
	e.database.SeedDocuments()
	e.database.Exec(`UPDATE "Application" SET "awaitingReview"=true WHERE id='app-invalid'`)
	req := pdfRequest(t, e)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	file, err := e.database.Store.RenderPDFArchive(ctx, req.TokenID, req.ProfileID, e.server.now,
		func(context.Context, []byte) ([]byte, error) {
			calls++
			cancel()
			return []byte(pdfFixture), ctx.Err()
		})
	if calls != 1 || err != context.Canceled || file.Body != nil || file.ContentDisposition != "" {
		t.Fatalf("canceled archive: %v, calls=%d", err, calls)
	}
}

func TestPDFArchiveCountBeforeRendering(t *testing.T) {
	e := standaloneAPI(t)
	e.server.config.PDFRead, e.server.config.PDFArchive = true, true
	if err := WithPDFHTMLRenderer(func(context.Context, []byte) ([]byte, error) {
		t.Fatal("rendered an oversized selection")
		return nil, nil
	})(e.server); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 101; i++ {
		id := "archive-" + strconv.Itoa(i)
		e.database.Exec(`INSERT INTO "Application" (id,"profileId","updatedAt") VALUES (?,'profile-1',?)`, id, decisionStamp)
		e.database.Exec(`INSERT INTO "Document" (id,"applicationId",kind,units,"updatedAt") VALUES (?,?,'RESUME','[]',?)`, id, id, decisionStamp)
	}
	headers := bearer(e.issueToken(t, true))
	if r := e.request(t, "GET", "/api/mobile/v1/profile/documents.zip?profileId=profile-1", nil, headers); r.Code != 413 || r.Header().Get("Content-Disposition") != "" {
		t.Fatalf("oversized selection: %d", r.Code)
	}
}
