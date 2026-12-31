//go:build integration

package store_test

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestWritingSettingsConsumers(t *testing.T) {
	e := storetest.New(t)
	e.SeedDocuments()
	ctx := t.Context()
	const session = "web_0123456789abcdef0123456789abcdef"
	if err := e.Store.StartWebSession(ctx, session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	before, _, err := e.Store.WritingSettings(ctx, session, "", nil, e.Now)
	if err != nil {
		t.Fatal(err)
	}
	edit := domain.WritingEdit{Revision: before.Revision, Confirm: true}
	if err := json.Unmarshal([]byte(`{"paper":"LETTER","dateFormat":"NUMERIC","entrySkills":"false","docLanguage":"Dutch","strict":"false","aiThinking":"off","aiTimeoutSeconds":"37","creativity":"FAITHFUL"}`), &edit.Changes); err != nil {
		t.Fatal(err)
	}
	write := func() (bool, error) {
		_, replay, err := e.Store.WritingSettings(ctx, session, "consumer-test-key", &edit, e.Now)
		return replay, err
	}
	if !strings.HasPrefix(e.DatabaseURL(), "file:") {
		tx, err := e.DB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `LOCK TABLE "Setting" IN ROW EXCLUSIVE MODE`); err != nil {
			t.Fatal(err)
		}
		if _, err := write(); !errors.Is(err, store.ErrConflict) {
			t.Fatal("overlapping writer", err)
		}
		if err := tx.Rollback(); err != nil {
			t.Fatal(err)
		}
	}
	if replay, err := write(); err != nil || replay {
		t.Fatal("first save", replay, err)
	}
	job, err := e.Store.UnitSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"docLanguage", "strict", "aiThinking", "aiTimeoutSeconds", "creativity"} {
		if string(edit.Changes[key]) != `"`+job[key]+`"` {
			t.Fatal("worker ignored", key)
		}
	}
	doc, err := e.Store.GetDocumentRenderContext(ctx, "app-other", "profile-2", domain.DocumentKindResume, e.Now)
	if err != nil || doc.Layout.Paper != "LETTER" || doc.Layout.DateFormat != "NUMERIC" || doc.Layout.EntrySkills {
		t.Fatal("draft print defaults", err, doc.Layout)
	}
	if err := e.Store.EndWebSession(ctx, session); err != nil {
		t.Fatal(err)
	}
	if _, err := write(); !errors.Is(err, store.ErrUnauthorized) {
		t.Fatal("revoked replay", err)
	}
	if err := e.Store.StartWebSession(ctx, session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('customLanguages',?,?)`, `["French","\ud800"]`, e.Now)
	if _, _, err := e.Store.WritingSettings(ctx, session, "", nil, e.Now); !errors.Is(err, store.ErrConflict) {
		t.Fatal("lossy language projection", err)
	}
}
