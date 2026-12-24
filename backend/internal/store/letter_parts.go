package store

// LetterPart is a visible block in reading order. A nil Text requests the
// renderer's localized frame default. An edited empty string stays empty.
type LetterPart struct {
	ID   string  `json:"id"`
	Text *string `json:"text"`
}

// letterParts mirrors CoverLetterDocument. Keep localized defaults in the
// renderer so dates, greetings and private contact lines use its locale rules.
func (doc *DocumentRenderContext) letterParts() []LetterPart {
	omitted := map[string]bool{}
	for _, cut := range doc.Trimmed {
		if cut.Kind == "unit" && cut.Unit != nil {
			omitted[cut.Unit.ID] = true
		}
	}
	frame := map[string]string{}
	paragraphs := []LetterPart{}
	for _, unit := range doc.Units {
		text := documentTrim(unit.Text)
		switch unit.ID {
		case "sender", "date", "recipient", "greeting", "sign-off", "signature":
			frame[unit.ID] = text
		default:
			// Legacy paragraphs need not have a paragraph: prefix.
			if text != "" {
				paragraphs = append(paragraphs, LetterPart{ID: unit.ID, Text: &text})
			}
		}
	}
	parts := make([]LetterPart, 0, len(paragraphs)+6)
	addFrame := func(id string) {
		if text, saved := frame[id]; saved {
			parts = append(parts, LetterPart{ID: id, Text: &text})
		} else if !omitted[id] {
			parts = append(parts, LetterPart{ID: id})
		}
	}
	for _, id := range []string{"sender", "date", "recipient", "greeting"} {
		addFrame(id)
	}
	parts = append(parts, paragraphs...)
	// Unlike the other frame parts, a sign-off cut takes precedence even
	// when a stale sign-off is still present in the saved units.
	if !omitted["sign-off"] {
		closing, saved := frame["sign-off"]
		if !saved {
			closing = map[string]string{
				"WARM": "Warm regards,", "DIRECT": "Best,", "FORMAL": "Kind regards,",
			}[doc.Letter.Tone]
		}
		parts = append(parts, LetterPart{ID: "sign-off", Text: &closing})
	}
	addFrame("signature")
	return parts
}
