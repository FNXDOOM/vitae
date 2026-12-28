package store

import (
	"strings"
	"time"
)

// LanguageLabels exposes presentation labels without exposing a profile or an
// application. Names come from the same mappings used by the offline renderer.
type LanguageLabels struct {
	Locale    string
	Levels    map[string]string
	Headings  map[string]string
	Hiring    string
	Greeting  func(string) string
	Age       func(string, time.Time) (string, bool)
	Languages func([]struct{ Name, Level string }) string
}

func ResolveLanguageLabels(name string) LanguageLabels {
	labels := labelsForPrintLanguage(name)
	return LanguageLabels{
		Locale: labels.locale, Levels: labels.levels, Headings: labels.titles,
		Hiring: labels.hiringTeam, Greeting: labels.greet,
		Age: func(dob string, today time.Time) (string, bool) {
			years, ok := printAge(dob, today)
			if !ok {
				return "", false
			}
			return labels.age(years), true
		},
		Languages: func(values []struct{ Name, Level string }) string {
			profiles := make([]snapshotLanguage, 0, len(values))
			for _, value := range values {
				profiles = append(profiles, snapshotLanguage{Name: value.Name, Level: value.Level})
			}
			return labels.languages(profiles)
		},
	}
}

func ResolveDocumentLanguage(name, sample string) (string, string) {
	return printDocumentLanguage(name, sample)
}

type FrameLink struct {
	Label string
	URL   string
}

type FrameBasic struct {
	Name    string
	Email   string
	Phone   string
	DOB     string
	ShowAge bool
	City    string
	Country string
	Links   []FrameLink
}

type LetterFrameInput struct {
	Basic      FrameBasic
	Company    string
	Location   string
	Language   string
	Day        time.Time
	DateFormat string
	LinkMode   string
}

// DefaultLetterFrame assembles private contact parts only inside the backend.
// The input's profile never appears in a provider request by virtue of calling
// this helper: generation tasks use profileForPrompt's separate public projection.
func DefaultLetterFrame(input LetterFrameInput) map[string]string {
	labels := labelsForPrintLanguage(input.Language)
	name := documentTrim(input.Basic.Name)
	if name == "" {
		name = "Your name"
	}
	basic := input.Basic
	contacts := []printContact{
		{text: documentTrim(basic.Email)}, {text: documentTrim(basic.Phone)},
		{text: joinPrintNonEmpty([]string{basic.City, basic.Country}, ", ")},
	}
	for _, link := range basic.Links {
		href := printWebHref(link.URL)
		address := printDisplayLink(link.URL)
		text := address
		if !strings.EqualFold(input.LinkMode, "address") && href != "" && documentTrim(link.Label) != "" {
			text = documentTrim(link.Label)
		}
		contacts = append(contacts, printContact{text: text, href: href, address: address})
	}
	if basic.ShowAge {
		if age, ok := printAge(basic.DOB, input.Day); ok {
			contacts = append(contacts, printContact{text: labels.age(age)})
		}
	}
	for index := range contacts {
		if index < 3 && contacts[index].href == "" {
			contacts[index].href = printContactHref(contacts[index].text)
		}
	}
	items := contacts[:0]
	for _, contact := range contacts {
		if contact.text != "" {
			items = append(items, contact)
		}
	}
	sender := strings.Builder{}
	sender.WriteString(name)
	for _, contact := range items {
		text := contact.text
		if contact.address != "" {
			text = "[" + text + "](" + contact.address + ")"
		}
		sender.WriteString("\n" + text)
	}
	company := documentTrim(input.Company)
	recipient := labels.hiringTeam
	if company != "" {
		recipient = company + " · " + labels.hiringTeam
	}
	return map[string]string{
		"sender":    sender.String(),
		"date":      formatPrintLetterDate(input.Day.UTC().Format("2006-01-02"), input.DateFormat, labels),
		"recipient": joinPrintNonEmpty([]string{recipient, input.Location}, "\n"),
		"greeting":  labels.greet(company),
		"signature": name,
	}
}
