package ai

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const emailFormat = `You write the email a candidate sends their job application with, as JSON. The resume and the cover letter are attached to it.

- contactName and contactEmail: the person and the email address the posting says to send applications to, exactly as the posting writes them. Use null for anything the posting doesn't give; never guess an address.
- subject: the subject line. If the posting asks for a reference number or a particular subject line, use that.
- greeting: the salutation, usual for an email in its language, with its punctuation: the contact person by name when the posting names one, else the hiring team, e.g. "Dear Ledgerly team,".
- paragraphs: the email's paragraphs. No greeting, sign-off or name in them: those are separate.
- signOff: the closing line before the name, matching the tone, with its punctuation (e.g. "Warm regards,").
- The candidate's name is added after the sign-off; don't write it.`

func writeEmail(ctx context.Context, provider Provider, profile *Profile, execution DocumentExecution, job documentJob, options TaskOptions) (DocumentAnswer, error) {
	instructions := joinPrompt(emailFormat, guidanceForTask("write-email", options), toneRule(execution.Tone, options), truthfulness(options.Strict),
		candidateFacts(profile, execution.Facts), creativityRule(options), languageRule(options.Language), untrustedPostingRule, guidanceFor("house-style", options))
	var letter string
	if len(execution.Email.Paragraphs) > 0 {
		letter = "The cover letter it goes with:\n" + strings.Join(execution.Email.Paragraphs, "\n\n")
	}
	posting := utf16.Encode([]rune(job.Posting))
	prompt := joinPrompt("The candidate's profile:\n"+profileForPrompt(profile), "The job:\n"+job.forResume(), letter, applicationFacts(execution.Facts),
		"The posting, for who to send it to and how:\n"+string(utf16.Decode(posting[:min(20000, len(posting))])))
	text := map[string]any{"type": "string"}
	contact := map[string]any{"type": "string", "nullable": true}
	required := []string{"contactName", "contactEmail", "subject", "greeting", "paragraphs", "signOff"}
	schema := mustJSON(map[string]any{"type": "object", "additionalProperties": false, "required": required, "properties": map[string]any{
		"contactName": contact, "contactEmail": contact, "subject": text, "greeting": text, "signOff": text, "paragraphs": map[string]any{"type": "array", "items": text},
	}})
	response, err := provider.Complete(ctx, CompletionRequest{Task: "write-email", System: instructions, SchemaName: "application_email", Schema: schema,
		Messages: []ChatMessage{{Role: "user", Content: prompt}}, Creativity: options.Creativity})
	if err != nil {
		return DocumentAnswer{}, err
	}
	for _, key := range required {
		if value, ok := response.Data[key]; !ok || value == nil && key != "contactName" && key != "contactEmail" {
			return DocumentAnswer{}, fmt.Errorf("%s: incomplete email", ErrInvalidOutput)
		}
	}
	answer, err := decodeStructured[struct {
		ContactName, ContactEmail, Subject, Greeting, SignOff string
		Paragraphs                                            []*string
	}](response)
	if err != nil {
		return DocumentAnswer{}, err
	}
	signOff := trim(answer.SignOff)
	if strings.EqualFold(languageForDocument(execution, options, job.Details.Language), "English") || signOff == "" {
		signOff = toneSignOff(execution.Tone)
	}
	paragraphs := make([]letterParagraph, len(answer.Paragraphs))
	for i, p := range answer.Paragraphs {
		if p == nil {
			return DocumentAnswer{}, fmt.Errorf("%s: invalid email paragraph", ErrInvalidOutput)
		}
		paragraphs[i].Text = *p
	}
	parts := []string{trim(answer.Greeting)}
	for _, p := range stripParagraphFrame(paragraphs, signOff) {
		if trim(p.Text) != "" {
			parts = append(parts, trim(p.Text))
		}
	}
	if len(parts) == 1 || trim(answer.Subject) == "" {
		return DocumentAnswer{}, fmt.Errorf("%s: empty email", ErrInvalidOutput)
	}
	parts = append(parts, trim(signOff+"\n"+trim(profile.Basics.Name)))
	written := []domain.DocumentUnit{
		{ID: "subject", Label: "Subject", Text: strings.Join(strings.Fields(answer.Subject), " ")},
		{ID: "body", Label: "Message", Text: joinPrompt(parts...)},
	}
	if options.Strict {
		written = guardUnits(written, guardSources(profile, job.extracted(), job.Posting, execution.Facts, time.Now().UTC()))
	}
	return DocumentAnswer{Units: written, ContactName: answer.ContactName, ContactEmail: answer.ContactEmail, PromptVersion: writtenWith("write-email@3", instructions, options)}, nil
}
