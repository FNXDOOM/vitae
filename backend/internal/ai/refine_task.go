package ai

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type refinementAnswer struct {
	Reply string
	Edits []struct {
		Document string
		UnitID   string `json:"unitId"`
		Text     string
		Serves   *[]int
	}
	Tone     *string
	Declined bool
}

type RefinementInput struct {
	Viewing               domain.DocumentKind
	Resume, Letter, Email []domain.DocumentUnit
}

func refineComplete(ctx context.Context, provider Provider, input RefinementInput, profile *Profile, execution DocumentExecution, job documentJob, options TaskOptions) (DocumentAnswer, error) {
	looking := "the resume"
	if input.Viewing == domain.DocumentKindCoverLetter {
		looking = "the cover letter"
	}
	instructions := joinPrompt(
		`You help a candidate refine their tailored resume, cover letter and application email for one job, and answer as JSON.

- Each edit replaces one unit's whole text: give its document (RESUME, COVER_LETTER or EMAIL), its unitId and the new text. For a role or project, write bullets one per line without bullet characters.
- Never edit a certification, a publication or a custom section (a resume unit whose unitId starts with "certification:", "publication:" or "custom-"): it's the candidate's own, as they wrote it. If asked to, say they can edit it or leave it out themselves.
- tone: set it (WARM, DIRECT or FORMAL) only when the request asks for a different tone for the letter; otherwise null. When you change the tone, rewrite the letter's paragraphs to match.
- If the request needs facts the profile doesn't have (a skill, employer, number, credential…), don't make them up: set declined to true, make no edits, and say in reply what the candidate could add to their profile first.
- reply: what you changed, or why you didn't.
- Each edit has its serves.`,
		servesRule, guidanceForTask("refine-chat", options), "Current letter tone: "+toneLabel(execution.Tone)+".", truthfulness(options.Strict),
		candidateFacts(profile, execution.Facts), creativityRule(options), languageRule(options.Language), untrustedPostingRule, guidanceFor("house-style", options),
	)
	var emailPrompt string
	group := input.Viewing == store.DocumentSetScope
	if group {
		looking = "the selected drafts together"
		instructions = joinPrompt(instructions, "Only revise the supplied units. Only change tone when revising a supplied letter paragraph. For EMAIL, revise only the one-line subject and message body. Never change a recipient. No email will be sent.")
	}
	if input.Viewing == domain.DocumentKindEmail {
		looking = "the application email"
		instructions = joinPrompt(instructions, "Only revise the supplied EMAIL subject or body. The subject must be one line. Never change the recipient or letter tone. No email will be sent.")
	}
	if len(input.Email) > 0 {
		// Do not send recipient fields, labels or private verification metadata.
		parts := make([]map[string]string, 0, len(input.Email))
		for _, unit := range input.Email {
			parts = append(parts, map[string]string{"id": unit.ID, "text": unit.Text})
		}
		emailPrompt = "The email's units:\n" + marshalIndent(parts)
	}
	if execution.TargetUnitID != "" {
		instructions = joinPrompt(instructions, "Only edit the selected unit. Leave tone null. If the request needs another unit, decline and explain why.")
		looking += " unit " + execution.TargetUnitID
	}
	parts := []string{
		"The candidate's profile:\n" + profileForPrompt(profile),
		"The job:\n" + job.forResume(),
		"The resume's units:\n" + promptWording(input.Resume),
		"The cover letter's units:\n" + promptWording(input.Letter),
		emailPrompt,
		applicationFacts(execution.Facts),
		"(I'm looking at " + looking + ".) " + execution.Request,
	}
	var messages []ChatMessage
	if group {
		for _, turn := range execution.Conversation {
			messages = append(messages, ChatMessage{Role: turn.Role, Content: turn.Text})
		}
	}
	messages = append(messages, ChatMessage{Role: "user", Content: joinPrompt(parts...)})
	response, err := provider.Complete(ctx, CompletionRequest{Task: "refine-chat", System: instructions, SchemaName: "refinement",
		Messages: messages, Schema: refineSchema(), Creativity: options.Creativity})
	if err != nil {
		return DocumentAnswer{}, err
	}
	answer, err := decodeStructured[refinementAnswer](response)
	if err != nil {
		return DocumentAnswer{}, err
	}
	output := DocumentAnswer{Reply: trim(answer.Reply), PromptVersion: writtenWith("refine-chat@11", instructions, options)}
	if answer.Declined {
		return output, nil
	}
	if answer.Tone != nil && execution.TargetUnitID == "" && (input.Viewing == domain.DocumentKindCoverLetter || group && len(input.Letter) > 0) {
		tone := strings.ToUpper(strings.TrimSpace(*answer.Tone))
		switch tone {
		case "WARM", "DIRECT", "FORMAL":
			if tone != execution.Tone {
				output.Tone = tone
			}
		}
	}
	englishClosing := output.Tone != "" && strings.EqualFold(languageForDocument(execution, options, job.Details.Language), "English")
	last := map[string]int{}
	for _, raw := range answer.Edits {
		kind := domain.DocumentKind(raw.Document)
		if !group && kind != input.Viewing || !store.EditableRefinementUnit(raw.UnitID) || execution.TargetUnitID != "" && raw.UnitID != execution.TargetUnitID {
			continue
		}
		if unit, found := input.currentUnit(kind, raw.UnitID); found {
			text := trim(raw.Text)
			if text == "" || text == unit.Text || englishClosing && raw.UnitID == "sign-off" {
				continue
			}
			edit := store.DocumentEdit{Document: kind, UnitID: raw.UnitID, Text: text, PreviousText: unit.Text, PreviousUnverified: unit.Unverified}
			if raw.Serves != nil {
				mapped := servedIndexes(*raw.Serves, job.requirements())
				edit.Serves = &mapped
			}
			key := string(kind) + ":" + raw.UnitID
			if existing, ok := last[key]; ok {
				output.Edits[existing] = edit
			} else {
				last[key] = len(output.Edits)
				output.Edits = append(output.Edits, edit)
			}
		}
	}
	// Only an existing English sign-off follows the selected tone. Never
	// synthesize a missing unit or replace a localized closing with English.
	if englishClosing {
		text := toneSignOff(output.Tone)
		if unit, ok := input.currentUnit(domain.DocumentKindCoverLetter, "sign-off"); ok && unit.Text != text {
			output.Edits = append(output.Edits, store.DocumentEdit{Document: domain.DocumentKindCoverLetter, UnitID: unit.ID, Text: text, PreviousText: unit.Text, PreviousUnverified: unit.Unverified})
		}
	}
	if options.Strict && len(output.Edits) > 0 {
		// Only the units already in the approved prompt can back a claim.
		evidence := strings.Join([]string{job.Posting, ownText(input.Resume), ownText(input.Letter), ownText(input.Email)}, "\n")
		sources := guardSources(profile, job.extracted(), evidence, execution.Facts, time.Now().UTC())
		for index := range output.Edits {
			if id := output.Edits[index].UnitID; id == "sign-off" || isFrameUnit(id) {
				continue
			}
			unverified := unverifiedFacts(output.Edits[index].Text, sources)
			if len(unverified) != 0 {
				output.Edits[index].Unverified = &unverified
			}
		}
	}
	return output, nil
}

// Keep verification and line mappings local for claim checking and undo.
func promptWording(units []domain.DocumentUnit) string {
	public := append([]domain.DocumentUnit(nil), units...)
	for i := range public {
		public[i].Unverified = nil
		public[i].Serves = nil
	}
	return marshalIndent(public)
}

func (input RefinementInput) currentUnit(kind domain.DocumentKind, id string) (domain.DocumentUnit, bool) {
	var units []domain.DocumentUnit
	switch kind {
	case domain.DocumentKindResume:
		units = input.Resume
	case domain.DocumentKindCoverLetter:
		units = input.Letter
	case domain.DocumentKindEmail:
		units = input.Email
	default:
		return domain.DocumentUnit{}, false
	}
	for _, unit := range units {
		if unit.ID == id {
			return unit, true
		}
	}
	return domain.DocumentUnit{}, false
}

func toneLabel(tone string) string {
	value, exists := toneValues[tone]
	if !exists {
		return "Warm"
	}
	return value.Label
}

func refineSchema() json.RawMessage {
	text := map[string]any{"type": "string"}
	indexes := map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "nullable": true}
	edit := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"document", "unitId", "text"}, "properties": map[string]any{"document": map[string]any{"type": "string", "enum": []string{"RESUME", "COVER_LETTER", "EMAIL"}}, "unitId": text, "text": text, "serves": indexes}}
	return mustJSON(map[string]any{"type": "object", "additionalProperties": false, "required": []string{"reply", "edits", "tone", "declined"}, "properties": map[string]any{"reply": text, "edits": map[string]any{"type": "array", "items": edit}, "tone": map[string]any{"type": "string", "nullable": true, "enum": []string{"WARM", "DIRECT", "FORMAL"}}, "declined": map[string]any{"type": "boolean"}}})
}
