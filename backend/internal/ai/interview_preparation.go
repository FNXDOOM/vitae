package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

const preparationFormat = `You write a short checklist to help a candidate get ready for one job interview, as JSON.

- items: things to do before this interview, most useful first. Each text is one line.
- why: where it comes from, e.g. "From a must-have", "For the payments gap", "From the posting".
- Never suggest claiming experience, skills or credentials the profile doesn't show.`

func prepareInterview(ctx context.Context, provider Provider, profile *Profile, e DocumentExecution, job documentJob, options TaskOptions) (DocumentAnswer, error) {
	instructions := joinPrompt(preparationFormat, guidanceForTask("prepare-interview", options), truthfulness(options.Strict), candidateFacts(profile, e.Facts), languageRule(options.Language), untrustedPostingRule, guidanceFor("house-style", options))
	round := e.Interview
	details := fmt.Sprintf("The interview: round %d", round.Round)
	if round.Minutes != nil {
		details += fmt.Sprintf(", %d minutes", *round.Minutes)
	}
	if round.Place != "" {
		details += ", " + round.Place
	}
	if trim(round.People) != "" {
		details += ", with " + strings.ReplaceAll(round.People, "\n", ", ")
	}
	if job.Details.Title == "" {
		job.Details.Title = round.Title
	}
	if job.Details.Role == "" {
		job.Details.Role = round.Role
	}
	prompt := joinPrompt("The candidate's profile:\n"+profileForPrompt(profile), "The job:\n"+job.forInterview(), details+".", applicationFacts(e.Facts))
	text := map[string]any{"type": "string"}
	item := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"text", "why"}, "properties": map[string]any{"text": text, "why": text}}
	schema := mustJSON(map[string]any{"type": "object", "additionalProperties": false, "required": []string{"items"}, "properties": map[string]any{"items": map[string]any{"type": "array", "items": item}}})
	response, err := provider.Complete(ctx, CompletionRequest{Task: "prepare-interview", System: instructions, SchemaName: "interview_checklist", Schema: schema, Messages: []ChatMessage{{Role: "user", Content: prompt}}, Creativity: options.Creativity})
	if err != nil {
		return DocumentAnswer{}, err
	}
	answer, err := decodeStructured[struct{ Items []struct{ Text, Why *string } }](response)
	if err != nil {
		return DocumentAnswer{}, err
	}
	var checklist []domain.PrepItem
	for _, row := range answer.Items {
		if row.Text == nil || row.Why == nil || strings.ContainsRune(*row.Text, 0) || strings.ContainsRune(*row.Why, 0) {
			return DocumentAnswer{}, fmt.Errorf("%s: invalid interview item", ErrInvalidOutput)
		}
		if value := trim(*row.Text); value != "" && len(checklist) < 6 {
			checklist = append(checklist, domain.PrepItem{Text: value, Why: trim(*row.Why)})
		}
	}
	if len(checklist) == 0 {
		return DocumentAnswer{}, fmt.Errorf("%s: empty interview checklist", ErrInvalidOutput)
	}
	return DocumentAnswer{Checklist: checklist, PromptVersion: writtenWith("prepare-interview@2", instructions, options)}, nil
}

// Use the same public requirement fields as the original interview task.
// A partial match must never replace the extracted requirements.
func (job documentJob) forInterview() string {
	extracted := job.extracted()
	var match struct {
		Items []map[string]any `json:"items"`
	}
	if json.Unmarshal(job.RawMatch, &match) != nil || match.Items == nil {
		return jobForPrompt(extracted)
	}
	requirements := make([]map[string]any, 0, len(match.Items))
	for _, row := range match.Items {
		text, ok := row["requirement"].(string)
		result, _ := row["result"].(string)
		ids, valid := row["experienceIds"].([]any)
		if !ok || !valid || result != "gap" && result != "partial" && result != "covered" {
			return jobForPrompt(extracted)
		}
		for _, id := range ids {
			if _, ok := id.(string); !ok {
				return jobForPrompt(extracted)
			}
		}
		for _, field := range []string{"skill", "note", "addable"} {
			value, exists := row[field]
			if _, ok := value.(string); !exists && field != "addable" || value != nil && !ok {
				return jobForPrompt(extracted)
			}
		}
		item := map[string]any{"requirement": text, "inProfile": result, "note": row["note"]}
		if must, exists := row["mustHave"]; exists {
			if _, ok := must.(bool); !ok {
				return jobForPrompt(extracted)
			}
			item["mustHave"] = must
		}
		requirements = append(requirements, item)
	}
	return string(marshalIndent(map[string]any{"title": extracted.Title, "company": extracted.Company, "role": extracted.Role, "location": extracted.Location, "requirements": requirements}))
}
