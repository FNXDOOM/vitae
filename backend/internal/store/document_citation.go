package store

import "strings"

// PlainCitation applies the same whitespace, bold and italic recognition used
// by the document renderer. AI prompts receive citation text, never its marks.
func PlainCitation(text string) string {
	var builder strings.Builder
	for _, span := range printCitationSpans(strings.TrimSpace(text)) {
		builder.WriteString(span.text)
	}
	return builder.String()
}
