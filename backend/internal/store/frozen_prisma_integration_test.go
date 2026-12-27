//go:build integration

package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestFirstSendPrisma(t *testing.T) {
	if os.Getenv("DOSSIER_TEST_FIRST_SEND_PRISMA") != "1" {
		t.Skip("requires Node and the generated Prisma clients")
	}
	e := storetest.New(t)
	app := seedSnapshotApplication(t, e)
	timeout := time.Minute
	testTimeout := "30000"
	if os.Getenv("DOSSIER_TEST_DOCUMENT_BROWSER") == "1" {
		timeout = 3 * time.Minute
		testTimeout = "150000"
	}
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	var calls atomic.Int32
	// Flush headers while the web transaction holds the row. Prisma can
	// commit before reading the result of the competing Go transition.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && r.URL.Path == "/"+app.ID+"/edit-state" {
			application, appErr := e.Store.GetApplication(ctx, app.ID, "profile-1")
			doc, docErr := e.Store.GetDocument(ctx, app.ID, "profile-1", domain.DocumentKindResume)
			history, historyErr := e.Store.ListDocumentVersions(ctx, app.ID, "profile-1", domain.DocumentKindResume)
			if err := errors.Join(appErr, docErr, historyErr); err != nil {
				t.Errorf("read edit state: %v", err)
				http.Error(w, "edit state unavailable", http.StatusInternalServerError)
				return
			}
			var latest *string
			if len(history) > 0 {
				latest = &history[0].ID
			}
			if err := json.NewEncoder(w).Encode(map[string]any{
				"scope": map[string]any{
					"id": app.ID, "profileId": "profile-1", "document": doc.Kind, "documentId": doc.ID,
					"documentRevision": doc.UpdatedAt, "applicationRevision": application.UpdatedAt, "latestVersionId": latest,
				},
				"units": doc.Units, "history": history,
			}); err != nil {
				t.Error(err)
			}
			return
		}
		if kind, ok := strings.CutPrefix(r.URL.Path, "/"+app.ID+"/layout/"); ok && r.Method == "GET" {
			render, err := e.Store.GetDocumentRenderContext(ctx, app.ID, "profile-1", domain.DocumentKind(kind), time.Now())
			if err != nil {
				t.Errorf("read layout: %v", err)
				http.Error(w, "layout unavailable", http.StatusInternalServerError)
				return
			}
			if os.Getenv("DOSSIER_TEST_DOCUMENT_BROWSER") == "1" {
				html, renderErr := render.PrintHTML()
				if renderErr != nil {
					t.Errorf("standalone document HTML: %v", renderErr)
					http.Error(w, "standalone HTML unavailable", http.StatusInternalServerError)
					return
				}
				if err := json.NewEncoder(w).Encode(struct {
					store.DocumentRenderContext
					Standalone string `json:"standalone"`
				}{render, string(html)}); err != nil {
					t.Error(err)
				}
				return
			}
			if err := json.NewEncoder(w).Encode(render); err != nil {
				t.Error(err)
			}
			return
		}
		if r.Method == "POST" && r.URL.Path == "/"+app.ID+"/create" {
			key := r.URL.Query().Get("case")
			sent := e.Now.Add(-48 * time.Hour)
			status := domain.StatusInterview
			switch key {
			case "sent", "profile":
				status = domain.StatusSent
			case "tie":
				sent = e.Now
			case "interview":
			default:
				http.Error(w, "unknown case", http.StatusBadRequest)
				return
			}
			input := domain.TrackedApplication{
				TokenID: "token-snapshot", IdempotencyKey: "direct-" + key, ProfileID: "profile-1",
				Company: "Équipe 東京", Role: "Designer", Status: status, SentOn: &sent, Note: "  私用  ",
			}
			var created domain.Application
			var replay bool
			var err error
			create := func() {
				created, replay, err = e.Store.CreateTrackedApplication(ctx, input, e.Now)
			}
			if key == "profile" && strings.HasPrefix(e.DatabaseURL(), "file:") {
				// SQLite must wait for the profile writer. PostgreSQL can read
				// the prior committed version while the edit stays open.
				done := make(chan struct{})
				go func() {
					defer close(done)
					create()
				}()
				select {
				case <-done:
					t.Errorf("SQLite create returned before the profile edit committed: %v", err)
				case <-time.After(100 * time.Millisecond):
					w.(http.Flusher).Flush()
					<-done
				}
			} else {
				create()
			}
			if err != nil || replay {
				t.Errorf("create %s: replay=%v err=%v", key, replay, err)
				return
			}
			again, replay, err := e.Store.CreateTrackedApplication(ctx, input, e.Now.Add(time.Hour))
			if err != nil || !replay || again.ID != created.ID {
				t.Errorf("replay %s: replay=%v err=%v", key, replay, err)
				return
			}
			_, _ = w.Write([]byte(created.ID))
			return
		}
		revision, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("revision"))
		if err != nil || r.Method != "POST" || r.URL.Path != "/"+app.ID {
			http.Error(w, "invalid test request", http.StatusBadRequest)
			return
		}
		input := domain.StatusChangeInput{
			ApplicationID: app.ID, ProfileID: "profile-1", To: domain.StatusSent,
			ExpectedUpdatedAt: revision, Now: e.Now.Add(time.Minute), SentVia: "PORTAL",
		}
		if calls.Add(1) == 1 {
			result := make(chan error, 1)
			go func() {
				_, sendErr := e.Store.ChangeApplicationStatus(ctx, input)
				result <- sendErr
			}()
			select {
			case err = <-result:
				t.Errorf("send returned before Prisma released the write lock: %v", err)
			case <-time.After(100 * time.Millisecond):
				w.(http.Flusher).Flush()
				err = <-result
			}
		} else {
			_, err = e.Store.ChangeApplicationStatus(ctx, input)
		}
		switch {
		case errors.Is(err, store.ErrConflict):
			_, _ = w.Write([]byte("conflict"))
		case err != nil:
			t.Errorf("first send: %v", err)
		default:
			_, _ = w.Write([]byte("sent"))
		}
	}))
	defer server.Close()
	cmd := exec.CommandContext(ctx, "node", "node_modules/vitest/vitest.mjs", "run",
		"--project", "node", "--testTimeout", testTimeout, "src/test/first-send-helper.test.ts")
	cmd.Dir = filepath.Join("..", "..", "..")
	cmd.Env = append(os.Environ(), "DOSSIER_FIRST_SEND_DB="+e.DatabaseURL(),
		"DOSSIER_FIRST_SEND_URL="+server.URL+"/"+app.ID, "CI=1")
	var report string
	if os.Getenv("DOSSIER_TEST_DOCUMENT_BROWSER") == "1" {
		report = filepath.Join(t.TempDir(), "document-browser.txt")
		cmd.Env = append(cmd.Env, "DOSSIER_DOCUMENT_BROWSER_REPORT="+report)
	}
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Prisma journey: %v\n%s", err, output)
	}
	if report != "" {
		data, err := os.ReadFile(report)
		if err != nil || len(data) == 0 {
			t.Fatalf("missing document browser results: %v", err)
		}
		t.Logf("Document browser checks:\n%s", data)
	}
	if calls.Load() != 4 {
		t.Fatalf("expected one stale and three successful sends, got %d calls", calls.Load())
	}
}
