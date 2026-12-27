package store

import (
	"fmt"
	"regexp"
	"strings"
)

func (doc *DocumentRenderContext) defaultLetterPart(id string) string {
	labels := labelsForPrintLanguage(doc.Language)
	basics := doc.Profile.Basics
	name := documentTrim(basics.Name)
	if name == "" {
		name = "Your name"
	}
	company := documentTrim(doc.Letter.Company)
	switch id {
	case "sender":
		var contacts []string
		for _, item := range doc.contactItemsForLinks(labels, "address") {
			text := item.text
			if item.address != "" {
				text = "[" + item.text + "](" + item.address + ")"
			}
			contacts = append(contacts, text)
		}
		if len(contacts) == 0 {
			return name
		}
		return name + "\n" + strings.Join(contacts, " · ")
	case "date":
		return formatPrintLetterDate(doc.Letter.Date, doc.Layout.DateFormat, labels)
	case "recipient":
		recipient := labels.hiringTeam
		if company != "" {
			recipient = company + " · " + labels.hiringTeam
		}
		return joinPrintNonEmpty([]string{recipient, doc.Letter.Location}, "\n")
	case "greeting":
		return labels.greet(company)
	case "signature":
		return name
	case "sign-off":
		return map[string]string{"WARM": "Warm regards,", "DIRECT": "Best,", "FORMAL": "Kind regards,"}[doc.Letter.Tone]
	}
	return ""
}

var printLabelledContact = regexp.MustCompile(`^\[([^\]\n]+)\]\(([^)\s]+)\)$`)

func printContactsFromSender(line string) []printContact {
	var contacts []printContact
	for _, part := range regexp.MustCompile(`\s+·\s+`).Split(line, -1) {
		part = documentTrim(part)
		if part == "" {
			continue
		}
		if match := printLabelledContact.FindStringSubmatch(part); match != nil {
			if href := printWebHref(match[2]); href != "" {
				contacts = append(contacts, printContact{text: documentTrim(match[1]), href: href, address: match[2]})
				continue
			}
		}
		contacts = append(contacts, printContact{text: part, href: printContactHref(part)})
	}
	return contacts
}

func (doc *DocumentRenderContext) printLetterHTML() string {
	theme := resolvePrintTheme(doc.Layout.Theme, "SINGLE", 0)
	var sample []string
	for _, part := range doc.Letter.Parts {
		if part.ID != "sender" && part.ID != "date" && part.ID != "recipient" && part.ID != "greeting" && part.ID != "sign-off" && part.ID != "signature" {
			if part.Text != nil {
				sample = append(sample, *part.Text)
			}
		}
	}
	lang, direction := printDocumentLanguage(doc.Language, strings.Join(sample, " "))
	classes := printClass(theme.classes(), "letter")
	var out strings.Builder
	fmt.Fprintf(&out, `<article aria-label="Cover letter"`)
	if lang != "" {
		fmt.Fprintf(&out, ` lang="%s"`, printEscape(lang))
	}
	fmt.Fprintf(&out, ` dir="%s" class="%s" style="%s">`, direction, classes, theme.variables(doc.Layout.Paper, 0))
	if theme.bleed {
		out.WriteString(`<div aria-hidden class="sheetLayer"></div>`)
	}
	var signOff, paragraphText strings.Builder
	paragraphText.WriteString(`<div class="paragraphs">`)
	for _, part := range doc.Letter.Parts {
		switch part.ID {
		case "sender", "date", "recipient", "greeting", "sign-off", "signature":
			continue
		}
		text := ""
		if part.Text != nil {
			text = documentTrim(*part.Text)
		}
		if text != "" {
			paragraphText.WriteString(printUnit(part.ID, "paragraph", func(out *strings.Builder) { out.WriteString(printEscape(text)) }))
		}
	}
	paragraphText.WriteString(`</div>`)
	for _, part := range doc.Letter.Parts {
		text := ""
		if part.Text == nil {
			text = doc.defaultLetterPart(part.ID)
		} else {
			text = documentTrim(*part.Text)
		}
		switch part.ID {
		case "sender":
			lines := strings.Split(text, "\n")
			name := ""
			if len(lines) > 0 {
				name = documentTrim(lines[0])
				lines = lines[1:]
			}
			out.WriteString(printUnit("sender", "sender", func(out *strings.Builder) {
				nameClass := printClass("senderName", map[bool]string{true: "senderNameLarge"}[theme.largeName], map[bool]string{true: "senderNameCaps"}[theme.largeName && theme.uppercaseName])
				out.WriteString(`<p class="` + nameClass + `">` + printEscape(name) + `</p>`)
				for _, line := range lines {
					contacts := printContactsFromSender(line)
					if len(contacts) > 0 {
						out.WriteString(printContactLine(contacts))
					}
				}
			}))
		case "date":
			out.WriteString(printUnit("date", "letterDate", func(out *strings.Builder) { out.WriteString(printEscape(text)) }))
		case "recipient":
			out.WriteString(printUnit("recipient", "recipient", func(out *strings.Builder) {
				for _, line := range strings.Split(text, "\n") {
					if line = documentTrim(line); line != "" {
						out.WriteString(`<p>` + printEscape(line) + `</p>`)
					}
				}
			}))
		case "greeting":
			out.WriteString(printUnit("greeting", "greeting", func(out *strings.Builder) { out.WriteString(printEscape(text)) }))
		case "sign-off":
			signOff.WriteString(printUnit("sign-off", "", func(out *strings.Builder) { out.WriteString(printEscape(text)) }))
		case "signature":
			signOff.WriteString(printUnit("signature", "", func(out *strings.Builder) { out.WriteString(printEscape(text)) }))
		}
	}
	out.WriteString(paragraphText.String())
	if signOff.Len() > 0 {
		out.WriteString(`<div class="signOff">` + signOff.String() + `</div>`)
	}
	out.WriteString(`</article>`)
	return out.String()
}
