package store

import "strings"

// CitationExcerpt is the shared inline emphasis-aware citation label.
func CitationExcerpt(raw string) string {
	text := strings.Join(strings.Fields(PlainCitation(raw)), " ")
	characters := []rune(text)
	if len(characters) <= 40 {
		return text
	}
	cut := string(characters[:40])
	if space := strings.LastIndex(cut, " "); space > 20 {
		cut = cut[:space]
	}
	return strings.TrimRight(cut, " \t\r\n,;:") + "."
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
