package ai

import (
	"context"
	"testing"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type refinementFixture struct {
	tone  any
	edits []map[string]any
}

func (refinementFixture) Kind() string  { return "fixture" }
func (refinementFixture) Model() string { return "refine-fixture" }
func (f refinementFixture) Complete(context.Context, CompletionRequest) (CompletionResponse, error) {
	return CompletionResponse{Data: map[string]any{"reply": "Reviewed.", "tone": f.tone, "edits": f.edits, "declined": false}}, nil
}

func TestRefineIgnoresEmptyAndUnchangedEdits(t *testing.T) {
	input := RefinementInput{Viewing: domain.DocumentKindResume, Resume: []domain.DocumentUnit{
		{ID: "summary", Text: "Keep this", Unverified: &[]string{"Keep"}},
		{ID: "experience:1", Text: "Delivered work"},
	}}
	provider := refinementFixture{edits: []map[string]any{
		{"document": "RESUME", "unitId": "summary", "text": " Keep this "},
		{"document": "RESUME", "unitId": "experience:1", "text": "\n "},
	}}
	answer, err := refineComplete(t.Context(), provider, input, &Profile{}, DocumentExecution{}, documentJob{}, TaskOptions{})
	if err != nil || len(answer.Edits) != 0 {
		t.Fatalf("empty or unchanged replacement accepted: %+v %v", answer.Edits, err)
	}
}

func TestRefineLetterSignOff(t *testing.T) {
	input := RefinementInput{Viewing: domain.DocumentKindCoverLetter, Letter: []domain.DocumentUnit{{ID: "sign-off", Text: "Warm regards,"}}}
	for _, tc := range []struct{ language, tone, proposed, wantText, wantTone string }{
		{"English", "DIRECT", "", "Best,", "DIRECT"},
		{"English", "WARM", "", "", ""},
		{"French", "FORMAL", "Cordialement,", "Cordialement,", "FORMAL"},
		{"French", "DIRECT", "", "", "DIRECT"},
	} {
		provider := refinementFixture{tone: tc.tone}
		if tc.proposed != "" {
			provider.edits = []map[string]any{{"document": "COVER_LETTER", "unitId": "sign-off", "text": tc.proposed}}
		}
		answer, err := refineComplete(t.Context(), provider, input, &Profile{}, DocumentExecution{Tone: "WARM", Language: tc.language}, documentJob{}, TaskOptions{})
		if err != nil || answer.Tone != tc.wantTone || tc.wantText == "" && len(answer.Edits) != 0 ||
			tc.wantText != "" && (len(answer.Edits) != 1 || answer.Edits[0].Text != tc.wantText || answer.Edits[0].PreviousText != "Warm regards,") {
			t.Errorf("language %s, requested %s: %+v %v", tc.language, tc.tone, answer, err)
		}
	}
}

func TestRefineStrictUsesOnlyVerifiedDraftFacts(t *testing.T) {
	input := RefinementInput{Viewing: domain.DocumentKindResume, Resume: []domain.DocumentUnit{
		{ID: "summary", Text: "Improved by 37%"},
		{ID: "experience:1", Text: "Improved by 82%", Unverified: &[]string{"82%"}},
	}}
	provider := refinementFixture{edits: []map[string]any{{"document": "RESUME", "unitId": "summary", "text": "Delivered 37% and 82% growth"}}}
	answer, err := refineComplete(t.Context(), provider, input, &Profile{}, DocumentExecution{}, documentJob{}, TaskOptions{Strict: true})
	if err != nil || len(answer.Edits) != 1 || answer.Edits[0].Unverified == nil {
		t.Fatal("expected a flagged fact", err)
	}
	if flags := *answer.Edits[0].Unverified; len(flags) != 1 || flags[0] != "82%" {
		t.Fatal("wrong verification notes", flags)
	}
}
