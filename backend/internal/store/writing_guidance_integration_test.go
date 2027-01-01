//go:build integration

package store_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/ai"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
	"github.com/FNXDOOM/vitae/backend/internal/storetest"
)

func TestGuidanceRevisionAndExtensions(t *testing.T) {
	e := storetest.New(t)
	const session = "web_0123456789abcdef0123456789abcdef"
	ctx := t.Context()
	if err := e.Store.StartWebSession(ctx, session, e.Now, e.Now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.Exec(`INSERT INTO "Setting" ("key",value,"updatedAt") VALUES ('guidance',?,?)`,
		`{"tailor-resume":{"text":"Old","from":1,"metadata":{"future":true}},"future":["opaque"]}`, e.Now)
	catalog := ai.GuidanceCatalog()
	call := func(edit *domain.GuidanceEdit) (domain.WritingGuidance, bool, error) {
		return e.Store.WritingGuidance(ctx, session, "guidance-revision-test", catalog, edit, e.Now)
	}
	before, _, err := call(nil)
	if err != nil {
		t.Fatal(err)
	}
	change := &domain.GuidanceEdit{Key: "tailor-resume", Confirm: true, Revision: before.Revision, Text: json.RawMessage(`"Updated"`)}
	catalog[0].Version++
	if _, _, err := call(change); !errors.Is(err, store.ErrConflict) {
		t.Fatal("stale catalog", err)
	}
	fresh, _, err := call(nil)
	if err != nil || fresh.Items[0].Mine == nil || fresh.Items[0].Mine.From != 1 {
		t.Fatal("lost prior version", err)
	}
	change.Revision = fresh.Revision
	if _, replay, err := call(change); err != nil || replay {
		t.Fatal("conflict consumed receipt", replay, err)
	}
	values, err := e.Store.UnitSettings(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var saved, entry domain.JSONObject
	if json.Unmarshal([]byte(values["guidance"]), &saved) != nil || json.Unmarshal(saved["tailor-resume"], &entry) != nil ||
		string(saved["future"]) != `["opaque"]` || string(entry["metadata"]) != `{"future":true}` || string(entry["from"]) != "2" || string(entry["text"]) != `"Updated"` {
		t.Fatal("guidance extensions or version lost")
	}
	for _, malformed := range []string{
		`{"house-style":{"from":1,"text":"\udfff"}}`,
		`{"house-style":{"from":1,"text":"a","text":"b"}}`,
		`{"house-style":{"from":1,"text":"a"},"house-style":{"from":2,"text":"b"}}`,
	} {
		e.Exec(`UPDATE "Setting" SET value=? WHERE "key"='guidance'`, malformed)
		if _, _, err := call(nil); !errors.Is(err, store.ErrConflict) {
			t.Fatal("ambiguous guidance", err)
		}
	}
}
