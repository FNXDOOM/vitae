package store

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/printfont"
)

type themeDensity struct {
	paddingY, paddingX, gap, itemGap, fontSize, lineHeight float64
}

type photoBox struct {
	width, height float64
}

type resolvedPrintTheme struct {
	split, sidebarEnd, tintedSidebar, darkSidebar, bleed, sideHeadings bool
	centered, banner, timeline, largeName, uppercaseName               bool
	edgeBar, glow, quoteMark, scriptHeadline                           bool
	layout, shape, position, languageStyle                             string
	width, gap, paddingStart                                           float64
	density                                                            themeDensity
	headFamily, bodyFamily, accent, onAccent, highlight                string
	muted, glowColor, panelAccent, sheetBackground, word               string
	headingSize, headingWeight, headingPadding                         float64
	headingUppercase, headingRule                                      bool
	headingTracking, headingMarker                                     string
	nameSize, nameWeight                                               float64
	photoLarge                                                         bool
}

func printDensity(name string) themeDensity {
	switch name {
	case "COMPACT":
		return themeDensity{38, 42, 14, 7, 9.5, 1.42}
	case "AIRY":
		return themeDensity{62, 64, 26, 13, 10.5, 1.65}
	default:
		return themeDensity{50, 54, 20, 10, 10.5, 1.5}
	}
}

func squeezePrintDensity(base themeDensity, level int) themeDensity {
	if level <= 0 {
		return base
	}
	steps := [][5]float64{{0.7, 0.6, 0.65, 1, 1}, {0.65, 0.55, 0.6, 0.93, 1}, {0.6, 0.5, 0.55, 0.92, 0.95}, {0.55, 0.45, 0.5, 0.9, 0.88}}
	step := steps[min(level, 4)-1]
	round := func(value float64) float64 { return math.Round(value*100) / 100 }
	base.paddingY = math.Max(28, math.Round(base.paddingY*step[0]))
	base.gap = math.Max(8, math.Round(base.gap*step[1]))
	base.itemGap = math.Max(4, math.Round(base.itemGap*step[2]))
	base.lineHeight = math.Max(1.35, round(base.lineHeight*step[3]))
	base.fontSize = math.Max(9.25, round(base.fontSize*step[4]))
	return base
}

func printNumber(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func printRGB(hex string) (int, int, int, bool) {
	if !themeHighlight.MatchString(hex) {
		return 0, 0, 0, false
	}
	values := [3]int{}
	for i, start := range []int{1, 3, 5} {
		value, err := strconv.ParseInt(hex[start:start+2], 16, 32)
		if err != nil {
			return 0, 0, 0, false
		}
		values[i] = int(value)
	}
	return values[0], values[1], values[2], true
}

func overPrintWhite(hex string, share float64) string {
	r, g, b, ok := printRGB(hex)
	if !ok {
		return "#ffffff"
	}
	channel := func(value int) string {
		return fmt.Sprintf("%02x", int(math.Round(255+(float64(value)-255)*share)))
	}
	return "#" + channel(r) + channel(g) + channel(b)
}

func printLuminance(hex string) float64 {
	r, g, b, ok := printRGB(hex)
	if !ok {
		return 0
	}
	linear := func(value int) float64 {
		channel := float64(value) / 255
		if channel <= 0.04045 {
			return channel / 12.92
		}
		return math.Pow((channel+0.055)/1.055, 2.4)
	}
	return 0.2126*linear(r) + 0.7152*linear(g) + 0.0722*linear(b)
}

func printContrast(a, b string) float64 {
	light, dark := printLuminance(a), printLuminance(b)
	if dark > light {
		light, dark = dark, light
	}
	return (light + 0.05) / (dark + 0.05)
}

func lightPrintEnough(hex string, share, floor float64) string {
	if printLuminance(overPrintWhite(hex, share)) >= floor {
		return overPrintWhite(hex, share)
	}
	low, high := 0.0, share
	for range 12 {
		middle := (low + high) / 2
		if printLuminance(overPrintWhite(hex, middle)) >= floor {
			low = middle
		} else {
			high = middle
		}
	}
	return overPrintWhite(hex, low)
}

func darkestPrintPage(style, highlight string) string {
	if highlight == "" || style == "WHITE" {
		return "#ffffff"
	}
	share := 0.45
	if style == "TINT" {
		share = 0.18
	}
	return lightPrintEnough(highlight, share, 0.55)
}

func largePrintName(name string, width float64, uppercase bool) float64 {
	longest := 1
	for _, word := range strings.Fields(name) {
		longest = max(longest, len([]rune(word)))
	}
	factor := 0.58
	if uppercase {
		factor = 0.66
	}
	return math.Round(math.Max(34, math.Min(78, width/(float64(longest)*factor))))
}

func printPhotoBox(shape, place string, large bool, sidebarWidth float64) photoBox {
	tall := shape == "PORTRAIT" || shape == "ROUNDED_PORTRAIT" || shape == "ARCH"
	if large {
		width := sidebarWidth
		if place != "sidebar" {
			width = 150
			if tall {
				width = 168
			}
		}
		height := width
		if tall {
			height = math.Round(width * 4 / 3)
		}
		return photoBox{width, height}
	}
	if tall {
		if place == "sidebar" {
			return photoBox{96, 128}
		}
		return photoBox{72, 96}
	}
	if place == "sidebar" {
		return photoBox{104, 104}
	}
	return photoBox{80, 80}
}

func resolvePrintTheme(theme snapshotTheme, layout string, fit int) resolvedPrintTheme {
	if layout == "" {
		layout = theme.Layout
	}
	result := resolvedPrintTheme{
		split:      layout == "SPLIT" || layout == "SPLIT_END" || layout == "COLUMNS",
		sidebarEnd: layout == "SPLIT_END", sideHeadings: layout == "SIDE_HEADINGS",
		width: 150, gap: 28, density: squeezePrintDensity(printDensity(theme.Density), fit),
		largeName: theme.NameStyle == "LARGE" || theme.NameStyle == "LARGE_CAPS", uppercaseName: theme.NameStyle == "LARGE_CAPS",
		shape: theme.PhotoShape, position: theme.PhotoPosition, photoLarge: theme.PhotoSize == "LARGE",
		layout: layout, languageStyle: theme.LanguageStyle,
		word: documentTrim(theme.Word), edgeBar: theme.EdgeBar, quoteMark: theme.QuoteMark, scriptHeadline: theme.ScriptHeadline,
		accent: theme.Accent,
	}
	if layout == "COLUMNS" {
		result.width, result.gap = 216, 34
	}
	result.tintedSidebar = result.split && theme.SidebarStyle == "TINTED"
	result.darkSidebar = result.split && theme.SidebarStyle == "DARK"
	result.centered = !result.split && theme.Align == "CENTER"
	result.banner = theme.HeaderStyle == "BANNER"
	result.timeline = theme.DateStyle == "TIMELINE"
	if !result.split && result.position == "SIDEBAR" {
		result.position = "HEADER_END"
	}
	result.highlight = strings.ToLower(theme.Highlight)
	if !themeHighlight.MatchString(result.highlight) {
		result.highlight = ""
	}
	page := theme.PageStyle
	if result.highlight == "" {
		page = "WHITE"
	}
	result.glow = theme.Glow && result.highlight != ""
	result.bleed = page != "WHITE" || theme.EdgeBar || theme.VerticalWord || result.glow
	if page != "WHITE" {
		result.muted = "#524e47"
		if page == "TINT" {
			result.sheetBackground = darkestPrintPage(page, result.highlight)
		} else {
			direction := "100deg"
			if page == "FADE_DOWN" {
				direction = "180deg"
			}
			result.sheetBackground = "linear-gradient(" + direction + ",#ffffff 0%," + lightPrintEnough(result.highlight, 0.2, 0.55) + " 46%," + darkestPrintPage(page, result.highlight) + " 100%)"
		}
	}
	if result.glow {
		result.glowColor = lightPrintEnough(result.highlight, 1, 0.45)
	}
	result.panelAccent = "#f1ede6"
	if result.highlight != "" && printContrast(result.highlight, "#1d1c1a") >= 4.5 {
		result.panelAccent = result.highlight
	}
	result.paddingStart = result.density.paddingX
	if result.edgeBar {
		result.paddingStart += 24
	}
	if !themeHighlight.MatchString(result.accent) {
		result.accent = "#1d1c1a"
	}
	result.onAccent = "#ffffff"
	if printContrast(result.accent, "#1d1c1a") > printContrast(result.accent, "#ffffff") {
		result.onAccent = "#1d1c1a"
	}
	var ok bool
	if result.headFamily, ok = printfont.Family(theme.HeadFont); !ok {
		result.headFamily, _ = printfont.Family("NEWSREADER")
	}
	if result.bodyFamily, ok = printfont.Family(theme.BodyFont); !ok {
		result.bodyFamily, _ = printfont.Family("GEIST")
	}
	result.nameSize, result.nameWeight = 25, 600
	if printfont.Serif(theme.HeadFont) {
		result.nameSize, result.nameWeight = 30, 500
	}
	switch theme.HeadingStyle {
	case "RULE":
		result.headingSize, result.headingWeight, result.headingPadding, result.headingRule = 12, 600, 3, true
	case "CAPS":
		result.headingSize, result.headingWeight, result.headingUppercase, result.headingTracking = 9.5, 600, true, ".14em"
	case "BAR":
		result.headingSize, result.headingWeight, result.headingUppercase, result.headingTracking, result.headingMarker = 9.5, 700, true, ".14em", "bar"
	case "BAND":
		result.headingSize, result.headingWeight, result.headingUppercase, result.headingTracking, result.headingMarker = 9.5, 600, true, ".14em", "band"
	case "WIDE":
		result.headingSize, result.headingWeight, result.headingUppercase, result.headingTracking = 11.5, 700, true, ".18em"
	case "BOLD_RULE":
		result.headingSize, result.headingWeight, result.headingPadding, result.headingRule = 11, 700, 3, true
		result.headingUppercase, result.headingTracking, result.headingMarker = true, ".03em", "bold"
	default:
		result.headingSize, result.headingWeight, result.headingTracking = 15, 500, "-.005em"
	}
	return result
}

func (theme resolvedPrintTheme) classes() string {
	classes := []string{"page"}
	for _, choice := range []struct {
		className string
		enabled   bool
	}{
		{"split", theme.split}, {"sidebarEnd", theme.sidebarEnd}, {"tintedSidebar", theme.tintedSidebar},
		{"darkSidebar", theme.darkSidebar}, {"sideHeadings", theme.sideHeadings}, {"centered", theme.centered},
		{"banner", theme.banner}, {"timeline", theme.timeline}, {"bleed", theme.bleed}, {"edgeBar", theme.edgeBar},
	} {
		if choice.enabled {
			classes = append(classes, choice.className)
		}
	}
	if theme.headingMarker != "" {
		classes = append(classes, "heading"+strings.ToUpper(theme.headingMarker[:1])+theme.headingMarker[1:])
	}
	return strings.Join(classes, " ")
}

func (theme resolvedPrintTheme) variables(paper string, nameSize float64) string {
	height := 905.0
	if paper == "LETTER" {
		height = 828
	}
	var out strings.Builder
	write := func(name string, value any) {
		fmt.Fprintf(&out, "--%s:%v;", name, value)
	}
	write("page-height", printNumber(height))
	if paper == "LETTER" {
		write("paper-width", "215.9")
		write("paper-height", "279.4")
	} else {
		write("paper-width", "210")
		write("paper-height", "297")
	}
	write("pad-y", printNumber(theme.density.paddingY))
	write("pad-x", printNumber(theme.density.paddingX))
	write("gap", printNumber(theme.density.gap))
	write("item-gap", printNumber(theme.density.itemGap))
	write("font-size", printNumber(theme.density.fontSize))
	write("line-height", printNumber(theme.density.lineHeight))
	write("head-font", theme.headFamily)
	write("body-font", theme.bodyFamily)
	write("accent", theme.accent)
	if nameSize > 0 {
		write("name-size", printNumber(nameSize))
		write("name-weight", 800)
	} else {
		write("name-size", printNumber(theme.nameSize))
		write("name-weight", printNumber(theme.nameWeight))
	}
	write("heading-size", printNumber(theme.headingSize))
	write("heading-weight", printNumber(theme.headingWeight))
	if theme.headingUppercase {
		write("heading-transform", "uppercase")
	} else {
		write("heading-transform", "none")
	}
	write("heading-tracking", theme.headingTracking)
	if theme.headingRule {
		write("heading-rule", 1)
	} else {
		write("heading-rule", 0)
	}
	write("heading-padding", printNumber(theme.headingPadding))
	write("sidebar-width", printNumber(theme.width))
	write("sidebar-gap", printNumber(theme.gap))
	if theme.banner {
		write("on-accent", theme.onAccent)
	}
	if theme.highlight != "" {
		write("highlight", theme.highlight)
	}
	if theme.muted != "" {
		write("doc-muted", theme.muted)
	}
	if theme.glow && theme.glowColor != "" {
		write("glow", theme.glowColor)
	}
	if theme.darkSidebar {
		write("panel-accent", theme.panelAccent)
	}
	if theme.sheetBackground != "" {
		write("sheet-bg", theme.sheetBackground)
	}
	if theme.edgeBar {
		write("pad-start", printNumber(theme.paddingStart))
		write("bar-width", 26)
		write("bar-inset", 36)
	}
	return out.String()
}
