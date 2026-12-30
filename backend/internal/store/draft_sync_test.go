package store

import (
	"encoding/json"
	"reflect"
	"strconv"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestDraftSelectionLimits(t *testing.T) {
	ids := make([]string, 2001)
	for i := range ids {
		ids[i] = "project:" + strconv.Itoa(i)
	}
	for op, limit := range map[domain.SectionOperation]int{domain.SyncProfile: 2000, domain.EntrySkills: 200} {
		e := domain.DraftSectionAddition{Selection: ids[:limit], UnitID: "project:one"}
		if !validEntryRequest(&e, op) {
			t.Fatal("rejected maximum selection", op)
		}
		e.Selection = ids[:limit+1]
		if validEntryRequest(&e, op) {
			t.Fatal("accepted oversized selection", op)
		}
	}
}

func TestSyncCustomRows(t *testing.T) {
	old := snapshotProfile{CustomSections: []snapshotCustomSection{{ID: "s", Title: "Private", Format: "LINES", Items: []snapshotCustomItem{{ID: "kept", Title: "Mine"}, {ID: "deleted", Title: "Saved"}}}}}
	live := snapshotProfile{CustomSections: []snapshotCustomSection{{ID: "s", Title: "Shared", Format: "INLINE", Items: []snapshotCustomItem{{ID: "kept", Title: "Theirs"}, {ID: "new", Title: "New"}}}, {ID: "other"}}}
	p := syncCopy(old, live, map[string]bool{"custom:s": true, "custom-item:kept": true})
	s := p.CustomSections[0]
	if len(p.CustomSections) != 1 || s.Format != "LINES" || s.Title != "Private" || len(s.Items) != 3 || s.Items[0].Title != "Mine" || s.Items[1].Title != "New" || s.Items[2].Title != "Saved" {
		t.Fatal(p)
	}
	s = syncCopy(old, live, nil).CustomSections[0]
	if s.Title != "Shared" || s.Format != "LINES" || s.Items[0].Title != "Theirs" || old.CustomSections[0].Items[0].Title != "Mine" {
		t.Fatal(s)
	}
}

func TestSyncUnitOrdering(t *testing.T) {
	p := snapshotProfile{Projects: []snapshotProject{{ID: "first"}, {ID: "second"}, {ID: "last"}}, CustomSections: []snapshotCustomSection{{ID: "inline", Format: "INLINE"}}}
	doc := DocumentRenderContext{Units: []domain.DocumentUnit{{ID: "project:first", Text: "My first"}, {ID: "project:last", Text: "My last"}, {ID: "custom-inline:inline", Text: "Private\nShared"}}}
	format := func(json.RawMessage, string) ([]domain.DocumentUnit, error) {
		return []domain.DocumentUnit{{ID: "project:first"}, {ID: "project:second", Text: "New"}, {ID: "project:last"}, {ID: "custom-inline:inline", Text: "Shared\nExtra"}}, nil
	}
	out := domain.DraftSectionChoices{}
	next, err := syncUnits(&doc, p, format, &out)
	if err != nil || len(out.Choices) != 2 || len(next) != 4 || next[0].Text != "My first" || next[1].Text != "New" || next[2].Text != "My last" || next[3].Text != "Private\nShared\nExtra" {
		t.Fatal(next, err)
	}
	doc.Units = next
	out = domain.DraftSectionChoices{}
	again, err := syncUnits(&doc, p, format, &out)
	if err != nil || len(out.Choices) != 0 || !reflect.DeepEqual(next, again) {
		t.Fatal(again, err)
	}
}
