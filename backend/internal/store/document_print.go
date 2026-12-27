package store

import (
	"fmt"
	"math"
)

// Tailored documents use the selected density at its original size. Only
// numbers from these tables enter CSS, never text from the theme or profile.
func (layout DocumentLayout) printCSS() string {
	const pageUnits = 640
	width, height := 210.0, 297.0
	if layout.Paper == "LETTER" {
		width, height = 215.9, 279.4
	}
	t := layout.Theme
	coloured := themeHighlight.MatchString(t.Highlight) && (t.PageStyle != "WHITE" || t.Glow)
	margin := "0"
	// A sheet painted to its edges repeats padding inside the page instead.
	if !coloured && !t.EdgeBar && !t.VerticalWord {
		y, x := 50.0, 54.0
		switch t.Density {
		case "COMPACT":
			y, x = 38, 42
		case "AIRY":
			y, x = 62, 64
		}
		mm := func(units float64) float64 {
			return math.Round(units*width/pageUnits*1000) / 1000
		}
		margin = fmt.Sprintf("%gmm %gmm", mm(y), mm(x))
	}
	return fmt.Sprintf("@page { size: %gmm %gmm; margin: %s; }\n:root { --u: %gmm; }\nhtml, body { background: #fff; }",
		width, height, margin, width/pageUnits)
}
