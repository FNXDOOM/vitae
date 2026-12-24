package store

import (
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestLetterDefaults(t *testing.T) {
	t.Parallel()
	for tone, closing := range map[string]string{"WARM": "Warm regards,", "FORMAL": "Kind regards,", "DIRECT": "Best,"} {
		doc := DocumentRenderContext{Letter: &LetterFrame{Tone: tone}}
		parts := doc.letterParts()
		if len(parts) != 6 {
			t.Fatalf("%s: got %d default parts", tone, len(parts))
		}
		for i, id := range []string{"sender", "date", "recipient", "greeting", "sign-off", "signature"} {
			part := parts[i]
			if part.ID != id {
				t.Fatalf("%s: part %d = %s, want %s", tone, i, part.ID, id)
			}
			if id == "sign-off" {
				if part.Text == nil || *part.Text != closing {
					t.Errorf("%s: wrong default closing", tone)
				}
			} else if part.Text != nil {
				t.Errorf("%s: expected localized default for %s", tone, id)
			}
			doc.Trimmed = append(doc.Trimmed, domain.TrimmedEntry{Kind: "unit", Unit: &domain.DocumentUnit{ID: id}})
		}
		if got := doc.letterParts(); got == nil || len(got) != 0 {
			t.Fatalf("%s: fully omitted letter should be an empty list", tone)
		}
	}
}

func TestLetterEdits(t *testing.T) {
	t.Parallel()
	date := "date"
	doc := DocumentRenderContext{
		Letter: &LetterFrame{Tone: "WARM"},
		Units: []domain.DocumentUnit{
			{ID: "sign-off", Text: "  "},
			{ID: "legacy", Text: "\ufeffEarlier\nline "},
			{ID: "paragraph:1", Text: "  "},
			{ID: "greeting", Text: ""},
			{ID: "paragraph:2", Text: " Later "},
		},
		Trimmed: []domain.TrimmedEntry{{Kind: "bullets", UnitID: &date}},
	}
	parts := doc.letterParts()
	if len(parts) != 8 || parts[1].ID != "date" {
		t.Fatalf("unexpected parts: %+v", parts)
	}
	for i, want := range []string{"", "Earlier\nline", "Later", ""} {
		if text := parts[i+3].Text; text == nil || *text != want {
			t.Errorf("part %d: expected explicit %q", i+3, want)
		}
	}
}
