package ai

import (
	"strings"
	"testing"
)

func TestGuidanceCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, item := range GuidanceCatalog() {
		d, ok := guidanceDefaults[item.Key]
		if !ok || seen[item.Key] || item.Version != d.Version || item.Own != d.Text || item.Mine != nil || item.Name == "" || item.About == "" {
			t.Fatalf("invalid catalog item %s", item.Key)
		}
		seen[item.Key] = true
	}
	if len(seen) != len(guidanceDefaults) {
		t.Fatal("missing guidance")
	}
}

func TestGuidancePromptIsolation(t *testing.T) {
	for _, tc := range []struct{ raw, want, version string }{
		{`{"answer-question":{"text":"Use concise examples.","from":1},"future":["unknown"]}`, "Use concise examples.", "answer-question@2+own"},
		{`{"write-email":{"text":"Unrelated advice","from":1}}`, guidanceDefaults["answer-question"].Text, "answer-question@2"},
		{`{}`, guidanceDefaults["answer-question"].Text, "answer-question@2"},
	} {
		f := &writingFixture{completion: CompletionResponse{Text: "Fixture answer"}}
		options := defaultTaskOptions(map[string]string{"guidance": tc.raw})
		out, err := answerQuestion(t.Context(), f, &Profile{}, DocumentExecution{Request: "Example?"}, documentJob{}, options)
		system := f.prompt.System
		if err != nil || out.PromptVersion != tc.version || !strings.Contains(system, tc.want) || !strings.Contains(system, answerFormat) || !strings.Contains(system, untrustedPostingRule) || strings.Contains(system, "Unrelated advice") {
			t.Fatal("guidance or fixed instructions changed", out.PromptVersion, err)
		}
	}
}
