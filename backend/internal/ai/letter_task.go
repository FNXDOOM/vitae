package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type letterAnswer struct {
	Recipient, Greeting string
	Paragraphs          []struct {
		Label  string
		Text   string
		Serves *[]int
	}
	SignOff string `json:"signOff"`
}

type DocumentFrameInputs struct {
	Company, Location, Language, DateFormat string
	Day                                     time.Time
}

func unitByID(units []domain.DocumentUnit) map[string]domain.DocumentUnit {
	values := map[string]domain.DocumentUnit{}
	for _, unit := range units {
		values[unit.ID] = unit
	}
	return values
}

func WithLetterFrame(units []domain.DocumentUnit, frame map[string]string) []domain.DocumentUnit {
	byID := unitByID(units)
	part := func(id string, label string) []domain.DocumentUnit {
		if unit, ok := byID[id]; ok {
			return []domain.DocumentUnit{unit}
		}
		if frame[id] != "" {
			return []domain.DocumentUnit{{ID: id, Label: label, Text: frame[id]}}
		}
		return nil
	}
	result := []domain.DocumentUnit{}
	result = append(result, part("sender", "Sender")...)
	result = append(result, part("date", "Date")...)
	result = append(result, part("recipient", "Recipient")...)
	result = append(result, part("greeting", "Greeting")...)
	for _, unit := range units {
		switch unit.ID {
		case "sender", "date", "recipient", "greeting", "sign-off", "signature":
			continue
		}
		result = append(result, unit)
	}
	if unit, ok := byID["sign-off"]; ok {
		result = append(result, unit)
	}
	result = append(result, part("signature", "Signature")...)
	return result
}

func letterComplete(ctx context.Context, provider Provider, profile *Profile, execution DocumentExecution, job documentJob, options TaskOptions) (DocumentAnswer, error) {
	instructions := joinPrompt(
		`You write a candidate's cover letter for one job, as JSON.

- recipient: the address block, one line per line: who it's for (the company's hiring team, or the contact person the posting names, at the company), then the place if the job has one. Usual for a letter in its language.
- greeting: the salutation before the first paragraph, usual for a letter in its language, with its punctuation.
- paragraphs: the letter's paragraphs. No greeting, sign-off or name in them: those are separate.
- label: a short English name for each paragraph's purpose, e.g. "Why this role", "The challenge", "Where I've solved it", "Closing".
- Where the job asks for something the profile doesn't have ("gap"), don't claim it.
- signOff: the closing line before the name, matching the tone, with its punctuation.
- Each paragraph has its serves.
- The sender's name, contact details and the date are added from the profile; don't write them.`,
		servesRule, guidanceForTask("write-cover-letter", options), "How to approach the letter:\n"+guidanceFor("letter-approach", options), toneRule(execution.Tone, options),
		truthfulness(options.Strict), candidateFacts(profile, execution.Facts), creativityRule(options), languageRule(options.Language),
		untrustedPostingRule, guidanceFor("house-style", options),
	)
	response, err := provider.Complete(ctx, CompletionRequest{
		Task: "write-cover-letter", System: instructions, SchemaName: "cover_letter",
		Messages: []ChatMessage{{Role: "user", Content: joinPrompt("The candidate's profile:\n"+profileForPrompt(profile), "The job:\n"+job.forResume(), applicationFacts(execution.Facts))}},
		Schema:   letterSchema(), Creativity: options.Creativity,
	})
	if err != nil {
		return DocumentAnswer{}, err
	}
	answer, err := decodeStructured[letterAnswer](response)
	if err != nil {
		return DocumentAnswer{}, err
	}
	language := languageForDocument(execution, options, job.Details.Language)
	signOff := trim(answer.SignOff)
	if strings.EqualFold(language, "English") || signOff == "" {
		signOff = toneSignOff(execution.Tone)
	}
	paragraphs := removeLetterFrame(answer.Paragraphs, signOff)
	units := []domain.DocumentUnit{}
	if recipient := recipientFromJob(answer.Recipient, job); recipient != "" {
		units = append(units, domain.DocumentUnit{ID: "recipient", Label: "Recipient", Text: recipient})
	}
	if text := trim(answer.Greeting); text != "" {
		units = append(units, domain.DocumentUnit{ID: "greeting", Label: "Greeting", Text: text})
	}
	sequence := 0
	for _, paragraph := range paragraphs {
		text := trim(paragraph.Text)
		if text == "" {
			continue
		}
		sequence++
		label := trim(paragraph.Label)
		if label == "" {
			label = fmt.Sprintf("Paragraph %d", sequence)
		}
		unit := domain.DocumentUnit{ID: fmt.Sprintf("paragraph:%d", sequence), Label: label, Text: text}
		if paragraph.Serves != nil {
			if values := servedIndexes(*paragraph.Serves, job.requirements()); len(values) > 0 {
				serveCopy := []domain.DocumentUnitServes{{Line: firstLine(text), Requirements: values}}
				unit.Serves = &serveCopy
			}
		}
		units = append(units, unit)
	}
	units = append(units, domain.DocumentUnit{ID: "sign-off", Label: "Sign-off", Text: signOff})
	if options.Strict {
		guarded := guardUnits(units, guardSources(profile, job.extracted(), job.Posting, execution.Facts, time.Now().UTC()))
		for index := range guarded {
			if isFrameUnit(guarded[index].ID) {
				guarded[index] = units[index]
			}
		}
		units = guarded
	}
	return DocumentAnswer{Units: units, PromptVersion: writtenWith("write-cover-letter@8", instructions, options)}, nil
}

type letterParagraph struct {
	Label, Text string
	Serves      *[]int
}

func removeLetterFrame(values []struct {
	Label, Text string
	Serves      *[]int
}, signOff string) []letterParagraph {
	result := make([]letterParagraph, len(values))
	for index, value := range values {
		result[index] = letterParagraph{Label: value.Label, Text: value.Text, Serves: value.Serves}
	}
	return stripParagraphFrame(result, signOff)
}

func stripParagraphFrame(result []letterParagraph, signOff string) []letterParagraph {
	if len(result) == 0 {
		return result
	}
	greeting := regexp.MustCompile(`(?i)^\s*(?:dear|hi|hello|hey|good (?:morning|afternoon|day))\b[^\n]{0,60}[,!:]?\s*(?:\n|$)`)
	result[0].Text = greeting.ReplaceAllString(result[0].Text, "")
	last := &result[len(result)-1]
	for _, closing := range []string{signOff, "Warm regards", "Kind regards", "Best regards", "Best", "Sincerely", "Yours sincerely", "Regards"} {
		closing = strings.TrimSuffix(strings.TrimRight(closing, "."), ",")
		if closing == "" {
			continue
		}
		pattern := `(?i)(?:\n+|[.!?][ \t]+)\s*` + regexp.QuoteMeta(strings.TrimSuffix(closing, ".")) + `[,.]?(?:\s*\n[^\n]{0,60})?\s*$`
		last.Text = trim(regexp.MustCompile(pattern).ReplaceAllString(last.Text, ""))
	}
	return result
}

func isFrameUnit(id string) bool {
	switch id {
	case "sender", "date", "recipient", "greeting", "signature":
		return true
	}
	return false
}

func normalizeLetter(value string) string {
	value = strings.ToLower(value)
	return strings.TrimSpace(regexp.MustCompile(`[^\p{L}\p{N}]+`).ReplaceAllString(value, " "))
}

func recipientFromJob(raw string, job documentJob) string {
	lines := textLines(raw)
	if len(lines) == 0 {
		return ""
	}
	who := lines[0]
	description := normalizeLetter(job.Posting + "\n" + job.Details.Location + "\n" + job.Details.Company)
	admitted := []string{}
	for _, line := range lines[1:] {
		if text := normalizeLetter(line); text != "" && strings.Contains(description, text) {
			admitted = append(admitted, line)
		}
	}
	if len(admitted) == 0 && strings.TrimSpace(job.Details.Location) != "" && !strings.Contains(strings.ToLower(job.Details.Location), "remote") {
		admitted = append(admitted, strings.TrimSpace(job.Details.Location))
	}
	return strings.Join(append([]string{who}, admitted...), "\n")
}

func letterSchema() json.RawMessage {
	text := map[string]any{"type": "string"}
	indexes := map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "nullable": true}
	paragraph := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"label", "text"}, "properties": map[string]any{"label": text, "text": text, "serves": indexes}}
	return mustJSON(map[string]any{"type": "object", "additionalProperties": false, "required": []string{"recipient", "greeting", "paragraphs", "signOff"}, "properties": map[string]any{"recipient": text, "greeting": text, "paragraphs": map[string]any{"type": "array", "items": paragraph}, "signOff": text}})
}

func FrameFromProfile(raw json.RawMessage, input DocumentFrameInputs, linkMode string) (map[string]string, error) {
	profile, err := ParseProfile(raw)
	if err != nil {
		return nil, err
	}
	locale, _ := store.ResolveDocumentLanguage(input.Language, "")
	if locale == "" {
		locale = input.Language
	}
	basic := store.FrameBasic{Name: profile.Basics.Name, Email: profile.Basics.Email, Phone: profile.Basics.Phone,
		DOB: profile.Basics.DOB, ShowAge: profile.Basics.ShowAge, City: profile.Basics.City, Country: profile.Basics.Country}
	for _, link := range profile.Basics.Links {
		basic.Links = append(basic.Links, store.FrameLink{Label: link.Label, URL: link.URL})
	}
	return store.DefaultLetterFrame(store.LetterFrameInput{Basic: basic, Company: input.Company, Location: input.Location,
		Language: locale, Day: input.Day, DateFormat: input.DateFormat, LinkMode: linkMode}), nil
}
