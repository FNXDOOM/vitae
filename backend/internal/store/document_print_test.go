package store

import (
	"strings"
	"testing"
)

func TestDocumentPrintCSS(t *testing.T) {
	t.Parallel()
	themes, err := builtInThemes()
	if err != nil {
		t.Fatal(err)
	}
	for _, theme := range themes {
		for _, paper := range []string{"A4", "LETTER"} {
			t.Run(theme.ID+"/"+paper, func(t *testing.T) {
				layout := DocumentLayout{Theme: theme, Paper: paper}
				size, unit := "210mm 297mm", "0.328125mm"
				margins := map[string]string{"REGULAR": "16.406mm 17.719mm", "COMPACT": "12.469mm 13.781mm", "AIRY": "20.344mm 21mm"}
				if paper == "LETTER" {
					size, unit = "215.9mm 279.4mm", "0.33734375mm"
					margins = map[string]string{"REGULAR": "16.867mm 18.217mm", "COMPACT": "12.819mm 14.168mm", "AIRY": "20.915mm 21.59mm"}
				}
				margin := margins[theme.Density]
				switch theme.ID {
				case "poster", "halo", "spine", "sorbet":
					margin = "0"
				}
				want := "@page { size: " + size + "; margin: " + margin + "; }\n:root { --u: " + unit + "; }\nhtml, body { background: #fff; }"
				if got := layout.printCSS(); got != want {
					t.Errorf("got %q, want %q", got, want)
				}
			})
		}
	}
}

func TestCustomPrintMargins(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		theme snapshotTheme
		bleed bool
	}{
		{"plain highlight", snapshotTheme{Highlight: "#123456", PageStyle: "WHITE"}, false},
		{"glow without highlight", snapshotTheme{Glow: true}, false},
		{"glow", snapshotTheme{Highlight: "#BEEF00", PageStyle: "WHITE", Glow: true}, true},
		{"fade", snapshotTheme{Highlight: "#abcdef", PageStyle: "FADE_DOWN"}, true},
		{"edge bar", snapshotTheme{EdgeBar: true}, true},
		{"word", snapshotTheme{VerticalWord: true}, true},
		{"invalid highlight", snapshotTheme{Highlight: "</style>", PageStyle: "TINT", Glow: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layout := DocumentLayout{Theme: tc.theme, Paper: "</style>"}
			css := layout.printCSS()
			if strings.Contains(css, "margin: 0;") != tc.bleed || strings.Contains(css, "<") {
				t.Fatal(css)
			}
		})
	}
}
