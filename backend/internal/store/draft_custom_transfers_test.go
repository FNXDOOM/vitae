package store

import (
	"strings"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestCustomTransferEligibility(t *testing.T) {
	t.Parallel()
	empty, _ := indexCustom(snapshotProfile{})
	section := snapshotCustomSection{ID: "one", Title: "Events", Format: "LINES", CountsAs: "EXTRA_ACTIVITIES", Items: []snapshotCustomItem{{ID: "line", Title: "Original", OnResumes: true}}}
	index := func(s snapshotCustomSection) customIndex {
		t.Helper()
		got, err := indexCustom(snapshotProfile{CustomSections: []snapshotCustomSection{s}})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	if _, err := indexCustom(snapshotProfile{CustomSections: []snapshotCustomSection{section, section}}); err != ErrConflict {
		t.Fatal("duplicate section", err)
	}
	duplicate := section
	duplicate.ID = "two"
	if _, err := indexCustom(snapshotProfile{CustomSections: []snapshotCustomSection{section, duplicate}}); err != ErrConflict {
		t.Fatal("ambiguous item", err)
	}
	own := index(section)
	marks := map[string]bool{"custom-item:line": true}
	unit := domain.DocumentUnit{ID: "custom-line:line", Text: "Displayed"}
	if _, _, ok := customPush(unit, own, empty, marks); ok {
		t.Fatal("recreated deleted parent")
	}
	marks["custom:one"] = true
	if plan, detail, ok := customPush(unit, own, empty, marks); !ok || plan.export.Items[0].Title != "Displayed" || detail != "Displayed" {
		t.Fatal("line wording", detail)
	}
	unit.Text = strings.Repeat("😀", 1501)
	if _, _, ok := customPush(unit, own, empty, marks); ok {
		t.Fatal("oversized title")
	}
	section.Format = "INLINE"
	unit.ID = "custom-inline:one"
	if _, _, ok := customPush(unit, index(section), empty, marks); ok {
		t.Fatal("oversized inline title")
	}
	unit.Text = strings.Repeat("Event\n", domain.MaxCustomItems+1)
	if _, _, ok := customPush(unit, index(section), empty, marks); ok {
		t.Fatal("too many items")
	}
	section.Format = "ENTRIES"
	live := index(section)
	section.Items[0].Title = "Private"
	unit = domain.DocumentUnit{ID: "custom-entry:line", Label: "Original", Text: "Profile wording"}
	plan, u, ok := customPull(unit, index(section), live, versionCopy{Edited: []string{"custom-item:line"}}, nil)
	if !ok || plan.item.Title != "Private" || u.Label != "Private" || u.Text != "Profile wording" {
		t.Fatal("manual title or imported text lost", u)
	}
}
