package store

import (
	"strings"
	"testing"
)

func TestCitationExcerpt(t *testing.T) {
	forty := strings.Repeat("🌱", 20)
	for input, expected := range map[string]string{
		" **One**\t two\nthree ": "One two three",
		forty:                    forty,
		forty + "b":              forty + "…",
		"Here is a long enough title,:;.\nfollowed by more":     "Here is a long enough title…",
		strings.Repeat("x", 20) + " " + strings.Repeat("z", 22): strings.Repeat("x", 20) + " " + strings.Repeat("z", 19) + "…",
	} {
		if got := CitationExcerpt(input); got != expected {
			t.Errorf("%q: got %q, want %q", input, got, expected)
		}
	}
}
