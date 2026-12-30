package ai

import (
	"strings"
	"testing"
)

func TestPreparationPrompt(t *testing.T) {
	const match = `{"items":[{"requirement":"Go","result":"gap","note":"Practice","skill":"PRIVATE-SKILL","experienceIds":["PRIVATE-ID"],"mustHave":false},{"requirement":"SQL","result":"covered","note":null,"skill":null,"experienceIds":[]}]}`
	job, err := parseDocumentJob([]byte(`{"requirements":[{"text":"Fallback"}]}`), []byte(match), "PRIVATE-POSTING")
	if err != nil {
		t.Fatal(err)
	}
	var e DocumentExecution
	e.Interview.Round = 2
	e.Interview.People = "Sam\nLee"
	e.Facts = []string{"Example fact"}
	f := &writingFixture{completion: CompletionResponse{Data: map[string]any{"items": []any{map[string]any{"text": " Prepare ", "why": " Gap "}}}}}
	answer, err := prepareInterview(t.Context(), f, &Profile{}, e, job, TaskOptions{})
	if err != nil || len(answer.Checklist) != 1 || answer.Checklist[0].Text != "Prepare" || answer.Checklist[0].Why != "Gap" {
		t.Fatal("checklist", err)
	}
	prompt := f.prompt.Messages[0].Content
	if strings.Contains(prompt, "PRIVATE-") || strings.Contains(prompt, "Fallback") || strings.Count(prompt, `"mustHave"`) != 1 || !strings.Contains(prompt, `"inProfile": "gap"`) || !strings.Contains(prompt, "round 2, with Sam, Lee.") || !strings.Contains(prompt, "Example fact") {
		t.Fatal("unexpected prompt fields", prompt)
	}
	job.RawMatch = []byte(`{"items":[{"requirement":"PRIVATE-BAD","result":"gap"}]}`)
	_, err = prepareInterview(t.Context(), f, &Profile{}, e, job, TaskOptions{})
	if err != nil || !strings.Contains(f.prompt.Messages[0].Content, "Fallback") || strings.Contains(f.prompt.Messages[0].Content, "PRIVATE-") {
		t.Fatal("invalid match must fall back to job requirements")
	}
	for _, bad := range []any{nil, []any{}, []any{map[string]any{"text": " ", "why": "gap"}}, []any{map[string]any{"text": "missing reason"}}, []any{map[string]any{"text": "bad\x00", "why": "gap"}}} {
		f.completion = CompletionResponse{Data: map[string]any{"items": bad}}
		if _, err = prepareInterview(t.Context(), f, &Profile{}, e, job, TaskOptions{}); err == nil {
			t.Error("accepted invalid checklist")
		}
	}
}
