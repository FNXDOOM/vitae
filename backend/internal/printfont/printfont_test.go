package printfont

import (
	"strings"
	"testing"
)

func TestBundledFonts(t *testing.T) {
	css, err := CSS()
	if err != nil {
		t.Fatal(err)
	}
	if len(css) == 0 || len(css) > 24<<20 {
		t.Fatalf("unexpected font stylesheet size: %d", len(css))
	}
	for _, want := range []string{"Vitae Newsreader", "Vitae IBM Plex Sans Arabic", "Vitae IBM Plex Sans JP", "Vitae Noto Sans SC", "--typeface-caveat"} {
		if !strings.Contains(css, want) {
			t.Errorf("font stylesheet lacks %q", want)
		}
	}
	for _, font := range []string{"GEIST", "INTER", "LORA", "NEWSREADER", "PLEX_MONO"} {
		if _, ok := Family(font); !ok {
			t.Errorf("missing theme font %s", font)
		}
	}
	if _, ok := Family("REMOTE"); ok {
		t.Fatal("unknown font accepted")
	}
}
