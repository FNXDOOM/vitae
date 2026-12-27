package store

import (
	"strings"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func TestPDFFileName(t *testing.T) {
	t.Parallel()
	date := time.Date(2026, 9, 27, 0, 1, 0, 0, time.FixedZone("local", 3600))
	for _, tc := range []struct {
		name string
		in   pdfName
		want string
	}{
		{"default", pdfName{pattern: defaultPDFPattern, name: "Zoë Müller", company: "東京"}, "Zoë Müller – 東京 – Resume.pdf"},
		{"missing middle", pdfName{pattern: defaultPDFPattern, name: " Jane Doe "}, "Jane Doe – Resume.pdf"},
		{"missing first", pdfName{pattern: "{company}_{name}_{doc}", name: "Jane Doe"}, "Jane Doe_Resume.pdf"},
		{"missing all", pdfName{pattern: defaultPDFPattern}, "Resume.pdf"},
		{"unknown token", pdfName{pattern: "{team} {name}", name: "{role}"}, "{team} {role}.pdf"},
		{"local day", pdfName{pattern: "{first} - {role} - {date}", name: "\ufeff李\u00a0明", role: " Developer "}, "李 - Developer - 2026-09-27.pdf"},
		{"illegal characters", pdfName{pattern: "{company}\x00\n{doc}", company: `AC/DC: "Live" <Tour>?*|\`}, "AC DC Live Tour Resume.pdf"},
		{"empty", pdfName{pattern: " — .. / : "}, "untitled.pdf"},
		{"reserved", pdfName{pattern: "...CoM0 "}, "CoM0_.pdf"},
		{"long", pdfName{pattern: "{name}", name: strings.Repeat("😀", 200)}, strings.Repeat("😀", 120) + ".pdf"},
		{"word boundary", pdfName{pattern: "{name}", name: strings.Repeat("a", 80) + " " + strings.Repeat("b", 50)}, strings.Repeat("a", 80) + ".pdf"},
		{"UTF-16 boundary", pdfName{pattern: "{name}", name: strings.Repeat("😀", 45) + " " + strings.Repeat("b", 100)}, strings.Repeat("😀", 45) + ".pdf"},
		{"trailing separators", pdfName{pattern: "{name}", name: strings.Repeat("a", 80) + " tail" + strings.Repeat(".", 200)}, strings.Repeat("a", 80) + " tail.pdf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.in.resolve(domain.DocumentKindResume, date); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestPDFDisposition(t *testing.T) {
	t.Parallel()
	const want = `attachment; filename="Zoe - __ (A)'!.pdf"; filename*=UTF-8''Zo%C3%AB%20%E2%80%93%20%F0%9F%98%80%20%28A%29%27!.pdf`
	if got := pdfDisposition("Zoë – 😀 (A)'!.pdf"); got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := pdfDisposition("a\r\n\"b\\*.pdf"); strings.ContainsAny(got, "\r\n") || !strings.Contains(got, `a%0D%0A%22b%5C%2A.pdf`) {
		t.Fatalf("unsafe download header %q", got)
	}
}
