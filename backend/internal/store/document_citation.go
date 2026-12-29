package store

import (
	"strings"
	"unicode/utf16"
)

// CitationExcerpt is the shared inline emphasis-aware citation label.
func CitationExcerpt(raw string) string {
	text := strings.Join(strings.FieldsFunc(PlainCitation(raw), documentSpace), " ")
	characters := utf16.Encode([]rune(text))
	if len(characters) <= 40 {
		return text
	}
	cut := characters[:40]
	for i := len(cut) - 1; i > 20; i-- {
		if cut[i] == ' ' {
			cut = cut[:i]
			break
		}
	}
	return strings.TrimRight(string(utf16.Decode(cut)), " ,;:.") + "…"
}

// PlainCitation applies the same whitespace, bold and italic recognition used
// by the document renderer. AI prompts receive citation text, never its marks.
func PlainCitation(text string) string {
	var builder strings.Builder
	for _, span := range printCitationSpans(strings.TrimSpace(text)) {
		builder.WriteString(span.text)
	}
	return builder.String()
}
