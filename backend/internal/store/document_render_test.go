package store

import (
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestResumeBodyColumns(t *testing.T) {
	t.Parallel()
	follow := true
	doc := DocumentRenderContext{FollowThemeLayout: &follow}
	doc.Layout.Theme.Layout = "SPLIT"
	doc.Units = []domain.DocumentUnit{{ID: "summary", Text: "\ufeff "}, {ID: "experience:gone", Text: "Missing"}}
	if got := doc.resumeColumns(); len(got) != 2 || len(got[0])+len(got[1]) != 0 {
		t.Fatalf("empty split body = %+v", got)
	}
	follow = false
	if got := doc.resumeColumns(); len(got) != 0 {
		t.Fatalf("empty single body = %+v", got)
	}
	doc.Profile.Experience = []snapshotExperience{{ID: "a"}, {ID: "b"}}
	doc.Units = []domain.DocumentUnit{{ID: "experience:b"}, {ID: "experience:a"}, {ID: "skills", Text: "Go"}}
	doc.Layout.Sections.Order = []string{"skills", "skills", "experience"}
	got := doc.resumeColumns()
	if len(got) != 1 || len(got[0]) != 2 || got[0][0].Key != "skills" || got[0][1].Key != "experience" {
		t.Fatalf("single body = %+v", got)
	}
	if rows := got[0][1].Entries; len(rows) != 2 || rows[0].ID != "b" || rows[1].ID != "a" {
		t.Fatalf("entry order = %+v", rows)
	}
}

func TestResumePhotoSignature(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, src string
		want      bool
	}{
		{"jpeg", "data:image/jpeg;base64,/9j/", true},
		{"png", "data:image/png;base64,iVBORw==", true},
		{"webp", "data:image/webp;base64,UklGRgAAAABXRUJQ", true},
		{"missing WebP marker", "data:image/webp;base64,UklGRgAAAAA=", false},
		{"mismatched", "data:image/png;base64,/9j/", false},
		{"svg", "data:image/svg+xml;base64,iVBORw==", false},
		{"external", "https://example.org/photo.jpg", false},
		{"oversized", "data:image/jpeg;base64,/9j/" + strings.Repeat("A", 700000), false},
		{"damaged", "data:image/jpeg;base64,/9j/!", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if validResumePhoto(test.src) != test.want {
				t.Fatalf("expected photo acceptance = %v", test.want)
			}
		})
	}
}

func TestLetterDayUsesServerTimezone(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 1, 2, 1, 0, 0, 0, time.UTC).In(time.FixedZone("west", -5*3600))
	if got := letterDay(now, nullTimestamp{}); got != "2026-01-01" {
		t.Errorf("draft day = %s", got)
	}
	sent := nullTimestamp{Time: time.Date(2025, 1, 1, 2, 0, 0, 0, time.UTC), Valid: true}
	if got := letterDay(now, sent); got != "2024-12-31" {
		t.Errorf("sent day = %s", got)
	}
}
