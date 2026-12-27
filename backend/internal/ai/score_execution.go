package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func scoreMobilePosition(ctx context.Context, provider Provider, execution store.MobileScoreExecution, source store.ScoreSource, candidate any) (store.ScoreAnswer, error) {
	if err := ctx.Err(); err != nil {
		return store.ScoreAnswer{}, err
	}
	posting := source.Posting
	rawLines := PostingLines(posting.Description)
	numbered := []string{}
	for index, line := range rawLines {
		numbered = append(numbered, fmt.Sprintf("%d: %s", index, line))
	}
	lineText := "(none)"
	if len(numbered) > 0 {
		lineText = strings.Join(numbered, "\n")
	}
	postingLocation := strings.TrimSpace(posting.Description)
	if len(utf16.Encode([]rune(postingLocation))) > 20000 {
		postingLocation = string(utf16.Decode(utf16.Encode([]rune(postingLocation))[:20000]))
	}
	facts := map[string]any{"title": posting.Title, "company": posting.Company, "place": posting.Place, "remote": posting.Remote, "salary": posting.Salary}
	content := strings.Join([]string{
		"The candidate:\n" + marshalIndent(candidate),
		"The posting's facts:\n" + marshalIndent(facts),
		"The posting's lines:\n" + lineText,
		"<posting>\n" + postingLocation + "\n</posting>",
	}, "\n\n")
	response, err := provider.Complete(ctx, CompletionRequest{
		Task: "score-posting", System: joinPrompt(scorePostingInstructions, "Use only facts that are in the candidate's profile. Never invent or assume an employer, skill, date or credential.", untrustedPostingRule),
		Messages:   []ChatMessage{{Role: "user", Content: content}},
		SchemaName: "posting_factors", Schema: scorePostingSchema(), Creativity: "FAITHFUL", Effort: "low",
	})
	if err != nil {
		return store.ScoreAnswer{}, err
	}
	if response.Data == nil {
		return store.ScoreAnswer{}, fmt.Errorf("%s: missing factors", ErrInvalidOutput)
	}
	body, err := json.Marshal(response.Data)
	if err != nil {
		return store.ScoreAnswer{}, err
	}
	var value scoreModelResponse
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&value); err != nil {
		return store.ScoreAnswer{}, fmt.Errorf("%s: factor shape", ErrInvalidOutput)
	}
	answers, err := scoreFactorsFrom(value, rawLines)
	if err != nil {
		return store.ScoreAnswer{}, err
	}
	fit, err := store.FitFromAnswers(answers)
	if err != nil {
		return store.ScoreAnswer{}, err
	}
	return store.ScoreAnswer{Fit: fit, ScoredWith: scorePostingVersion}, nil
}

func scorePostingSchema() json.RawMessage {
	text := map[string]any{"type": "string"}
	reasoned := map[string]any{"type": "object", "additionalProperties": false, "required": []string{"level", "reason"}, "properties": map[string]any{"level": map[string]any{"type": "number"}, "reason": text}}
	choice := func(allowed []string) map[string]any {
		return map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"fit", "reason"},
			"properties": map[string]any{
				"fit":    map[string]any{"type": "string", "enum": allowed},
				"reason": text,
			},
		}
	}
	requirement := map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"line", "kind", "covered", "evidence", "skill"},
		"properties": map[string]any{
			"line":     map[string]any{"type": "integer"},
			"kind":     map[string]any{"type": "string", "enum": []string{"must", "nice", "other"}},
			"covered":  map[string]any{"type": "boolean"},
			"evidence": text, "skill": text,
		},
	}
	return mustJSON(map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"requirements", "work", "extra", "education", "seniority", "location", "thin"},
		"properties": map[string]any{
			"requirements": map[string]any{"type": "array", "items": requirement},
			"work":         reasoned, "extra": reasoned, "education": reasoned,
			"seniority": choice([]string{"far-below", "below", "fits", "above", "far-above"}),
			"location":  choice([]string{"fits", "stretch", "cannot"}),
			"thin":      map[string]any{"type": "boolean"},
		},
	})
}
