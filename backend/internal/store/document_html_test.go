package store

import (
	"strings"
	"testing"
	"time"

	"errors"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestLegacyAddressPreference(t *testing.T) {
	doc := DocumentRenderContext{}
	doc.Profile.Basics.Links = []snapshotLink{{Label: "Portfolio", URL: "https://example.org/work"}}
	frame := LetterFrameInput{Basic: FrameBasic{Links: []FrameLink{{Label: "Portfolio", URL: "https://example.org/work"}}}}
	for mode, want := range map[string]string{"": "Portfolio", "ADDRESS": "example.org/work", "address": "example.org/work"} {
		doc.Layout.Sections.Links, frame.LinkMode = mode, mode
		if got := doc.contactItems(labelsForPrintLanguage(""))[0].text; got != want {
			t.Errorf("resume %q: %s", mode, got)
		}
		if got := DefaultLetterFrame(frame)["sender"]; !strings.Contains(got, "["+want+"](") {
			t.Errorf("letter %q: %s", mode, got)
		}
	}
}

func TestPrintHTMLLetterDefaultsAndEscaping(t *testing.T) {
	doc := &DocumentRenderContext{Language: "German", Layout: DocumentLayout{Theme: editorialSnapshotTheme(), Paper: "A4", DateFormat: "DAY_MONTH_YEAR"},
		Letter: &LetterFrame{Company: "Beispiel & Co", Location: "Berlin", Tone: "FORMAL", Date: "2026-03-27"}, today: time.Date(2026, 3, 27, 0, 0, 0, 0, time.UTC)}
	doc.Profile.Basics = snapshotBasics{Name: `Ada <script>alert(1)</script>`, Email: "ada@example.org", Links: []snapshotLink{{Label: "Site", URL: "example.org"}}}
	doc.Units = []domain.DocumentUnit{{ID: "paragraph:2", Text: "Zweiter <b>Text</b>"}, {ID: "paragraph:1", Text: "Erster Text"}}
	htmlBytes, err := doc.PrintHTML()
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	for _, want := range []string{
		`lang="de" dir="ltr"`, `27. März 2026`, `Beispiel &amp; Co · Personalabteilung`, `Ada &lt;script&gt;alert(1)&lt;/script&gt;`,
		`data-unit="paragraph:2"`, `Zweiter &lt;b&gt;Text&lt;/b&gt;`, `data-unit="sign-off">Kind regards,`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(html, `<script>alert`) || strings.Index(html, `data-unit="paragraph:2"`) > strings.Index(html, `data-unit="paragraph:1"`) ||
		strings.Index(html, `data-unit="sign-off"`) < strings.Index(html, `data-unit="paragraph:1"`) || !strings.HasSuffix(html, `</html>`) {
		t.Fatal("unsafe or out-of-order letter markup")
	}
	if !strings.Contains(html, `href="https://example.org/"`) || !strings.Contains(html, `<bdi dir="ltr">example.org</bdi>`) || strings.Contains(html, `<bdi dir="ltr">Site</bdi>`) {
		t.Fatal("tailored letter sender labels replaced addresses")
	}
}

func TestPrintHTMLResumeContentAndBidirection(t *testing.T) {
	doc := &DocumentRenderContext{Language: "Arabic", today: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	doc.Layout = DocumentLayout{Theme: editorialSnapshotTheme(), Paper: "A4", Sections: defaultSnapshotSectionLayout()}
	doc.Layout.Theme.NameStyle = "LARGE_CAPS"
	doc.Layout.Theme.VerticalWord = true
	doc.FollowThemeLayout = new(bool)
	doc.Profile.Basics = snapshotBasics{Name: "مهندس تجربة", Email: "ada@example.org", ShowAge: true, DOB: "1990-01-02"}
	doc.Profile.Skills = []snapshotSkill{{Name: "Go", Group: "Tools"}, {Name: "SQL", Group: "Tools"}, {Name: "Design"}}
	doc.Units = []domain.DocumentUnit{{ID: "summary", Text: "مرحبا بالعالم"}, {ID: "skills", Text: "Tools: Go · SQL\nDesign"}}
	htmlBytes, err := doc.PrintHTML()
	if err != nil {
		t.Fatal(err)
	}
	html := string(htmlBytes)
	for _, want := range []string{`lang="ar" dir="rtl"`, `مرحبا بالعالم`, `نبذة شخصية`, `Vitae IBM Plex Sans Arabic`, `nameLarge`, `nameCaps`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(html, `<p class="verticalWord">`) {
		t.Fatal("right-to-left document got a vertical ornament")
	}
	if !strings.Contains(html, `dir="ltr">ada@example.org</bdi>`) {
		t.Fatal("contact was not kept left-to-right")
	}
	if gol := strings.Index(html, `data-unit="skills"`); gol < 0 || gol < strings.Index(html, `data-unit="summary"`) {
		t.Fatal("skill unit missing")
	}
}

func TestPrintLocalization(t *testing.T) {
	year, month := 2024.0, 3.0
	if got := formatPrintMonthYear(&year, &month, labelsForPrintLanguage("German")); got != "März 2024" {
		t.Errorf("German month = %q", got)
	}
	if got := formatPrintMonthYear(&year, &month, labelsForPrintLanguage("Persian")); got != "مارس ۲۰۲۴" {
		t.Errorf("Persian month = %q", got)
	}
	if got := formatPrintMonthYear(&year, nil, labelsForPrintLanguage("Japanese")); got != "2024年" {
		t.Errorf("Japanese year = %q", got)
	}
	if got := formatPrintLetterDate("2025-03-07", "DAY_MONTH_YEAR", labelsForPrintLanguage("Japanese")); got != "2025年3月7日" {
		t.Errorf("Japanese date = %q", got)
	}
	if got := formatPrintLetterDate("2025-03-07", "NUMERIC", labelsForPrintLanguage("Arabic")); got != "07-03-2025" {
		t.Errorf("numeric date = %q", got)
	}
}

func TestPrintCitationAndTheme(t *testing.T) {
	spans := printCitationSpans(`Plain **bold** *italic* Dombrowe, V.* \*literal*`)
	html := printCitationHTML("**Bold** and *italic*")
	if len(spans) == 0 || html != `<strong>Bold</strong> and <em>italic</em>` {
		t.Fatalf("citation mismatch: %+v %s", spans, html)
	}
	theme := resolvePrintTheme(snapshotTheme{HeadFont: "INTER", BodyFont: "LORA", Accent: "#1d1c1a", Density: "REGULAR", PageStyle: "TINT", Highlight: "#000000"}, "SPLIT_END", 0)
	if !theme.bleed || theme.muted != "#524e47" || theme.sheetBackground == "" || printContrast(theme.accent, "#1d1c1a") != 1 {
		t.Fatalf("theme resolution = %+v", theme)
	}
	classes := theme.classes()
	if !strings.Contains(classes, "sidebarEnd") || !strings.Contains(classes, "bleed") {
		t.Fatal(classes)
	}
}

func TestPrintBaseHTMLFitIsTemporaryAndBounded(t *testing.T) {
	doc := &DocumentRenderContext{today: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	doc.Layout = DocumentLayout{Theme: editorialSnapshotTheme(), Paper: "LETTER", Sections: defaultSnapshotSectionLayout()}
	doc.Profile.Basics = snapshotBasics{Name: "Ada", Summary: "Summary"}
	for _, fit := range []int{-1, 5} {
		if _, err := doc.PrintBaseHTML(fit); !errors.Is(err, ErrValidation) {
			t.Fatalf("fit %d: %v", fit, err)
		}
	}
	doc.Letter = &LetterFrame{}
	if _, err := doc.PrintBaseHTML(1); !errors.Is(err, ErrValidation) {
		t.Fatalf("letter accepted base fit: %v", err)
	}
	doc.Letter = nil
	html, err := doc.PrintBaseHTML(4)
	if err != nil {
		t.Fatal(err)
	}
	text := string(html)
	for _, want := range []string{"--font-size:9.25", "--pad-y:28", "Summary", "--paper-height:279.4", "margin: 9.446mm 18.217mm"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q", want)
		}
	}
}
