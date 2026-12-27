package store

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestMobileTokenNamesPreserveDistinctSuffixes(t *testing.T) {
	for _, device := range []string{"Moto G62", strings.Repeat("書", 80)} {
		first := mobileTokenName(device, "pair_a"+strings.Repeat("1", 31))
		second := mobileTokenName(device, "pair_a"+strings.Repeat("2", 31))
		if first == second || utf8.RuneCountInString(first) > 60 || !utf8.ValidString(first) {
			t.Errorf("expected unique device names within the 60-character limit: %q and %q", first, second)
		}
	}
}
