package ai

import (
	"context"
	"fmt"
	"strings"
)

const messageFormat = `You write one short email a job candidate will send about an application, as JSON.

- subject: the email's subject line.
- body: the whole message, from the greeting to the sign-off and the candidate's name, in plain text with blank lines between paragraphs.
- Use only what's given: never invent experience, numbers, names or other offers.`

func writeMessage(ctx context.Context, provider Provider, profile *Profile, e DocumentExecution, job documentJob, options TaskOptions) (DocumentAnswer, error) {
	m := e.Message
	what := map[string]string{"follow-up": "A follow-up on an application that has had no answer.", "accept": "An acceptance of the job offer.", "more": "An answer to the job offer that asks whether there's room on the salary. Never threaten or invent other offers.", "decline": "A decline of the job offer."}[m.Command.Kind]
	if what == "" {
		return DocumentAnswer{}, fmt.Errorf("%s: invalid message kind", ErrConfig)
	}
	instructions := joinPrompt(messageFormat, "What to write: "+what, guidanceForTask("write-message", options), languageRule(options.Language), untrustedPostingRule, guidanceFor("house-style", options))
	name := profile.Basics.Name
	if name == "" {
		name = "the candidate"
	}
	if profile.Basics.Headline != "" {
		name += ", " + profile.Basics.Headline
	}
	name += "."
	if profile.Basics.Summary != "" {
		name += " " + profile.Basics.Summary
	}
	if job.Details.Title == "" {
		job.Details.Title = m.Title
	}
	if job.Details.Role == "" {
		job.Details.Role = m.Role
	}
	var sent, offer string
	if m.Sent != "" {
		sent = "The application was sent " + m.Sent + "."
	}
	if m.Command.Kind != "follow-up" {
		var parts []string
		if m.Salary != "" {
			parts = append(parts, "salary "+m.Salary)
		}
		if m.Start != "" {
			parts = append(parts, "starting "+m.Start)
		}
		if len(parts) == 0 {
			parts = append(parts, "no details kept")
		}
		if m.Posted == "" {
			m.Posted = "no salary"
		}
		offer = "The offer: " + strings.Join(parts, ", ") + ". The posting said: " + m.Posted + "."
	}
	prompt := joinPrompt("The candidate: "+name, "The job:\n"+jobForPrompt(job.extracted()), sent, offer, applicationFacts(e.Facts))
	text := map[string]any{"type": "string"}
	schema := mustJSON(map[string]any{"type": "object", "additionalProperties": false, "required": []string{"subject", "body"}, "properties": map[string]any{"subject": text, "body": text}})
	response, err := provider.Complete(ctx, CompletionRequest{Task: "write-message", System: instructions, SchemaName: "message", Schema: schema, Messages: []ChatMessage{{Role: "user", Content: prompt}}, Creativity: options.Creativity})
	if err != nil {
		return DocumentAnswer{}, err
	}
	output, err := decodeStructured[struct{ Subject, Body string }](response)
	if err != nil {
		return DocumentAnswer{}, err
	}
	subject, body := trim(output.Subject), trim(output.Body)
	if subject == "" || body == "" || strings.ContainsAny(subject, "\r\n\x00") || strings.ContainsRune(body, 0) {
		return DocumentAnswer{}, fmt.Errorf("%s: invalid message", ErrInvalidOutput)
	}
	return DocumentAnswer{Subject: subject, Body: body, PromptVersion: writtenWith("write-message@2", instructions, options)}, nil
}
