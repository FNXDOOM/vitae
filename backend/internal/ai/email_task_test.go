package ai

import (
	"context"
	"strings"
	"testing"
)

type writingFixture struct {
	refinementFixture
	completion CompletionResponse
	prompt     CompletionRequest
}

func (f *writingFixture) Complete(_ context.Context, r CompletionRequest) (CompletionResponse, error) {
	f.prompt = r
	return f.completion, nil
}

func TestWriteEmailPromptAndOutput(t *testing.T) {
	profile := &Profile{}
	profile.Basics.Name = "Ariel"
	exec := DocumentExecution{Tone: "DIRECT", Facts: []string{"Fixture fact"}}
	exec.Email.Paragraphs = []string{"A cover letter paragraph."}
	exec.Email.StartupAddress = "PRIVATE-STARTUP@example.invalid"
	exec.OriginalUnits = []byte(`"PRIVATE-DRAFT"`)
	f := &writingFixture{completion: CompletionResponse{Data: map[string]any{
		"contactName": nil, "contactEmail": nil, "subject": " Design\n  role ", "greeting": "Hi team,", "paragraphs": []string{"Hi team,\nI am interested.\nBest,\nAriel"}, "signOff": "Cordialement,",
	}}}
	for _, tc := range []struct{ language, closing string }{{"English", "Best,"}, {"French", "Cordialement,"}} {
		exec.Language = tc.language
		out, err := writeEmail(t.Context(), f, profile, exec, documentJob{Posting: "Public posting"}, TaskOptions{Language: tc.language})
		if err != nil || len(out.Units) != 2 || out.Units[0].Text != "Design role" || out.Units[1].Text != "Hi team,\n\nI am interested.\n\n"+tc.closing+"\nAriel" || !strings.HasPrefix(out.PromptVersion, "write-email@3") {
			t.Fatalf("email formatting: %+v %v", out, err)
		}
		prompt := f.prompt.Messages[0].Content
		if f.prompt.Task != "write-email" || f.prompt.SchemaName != "application_email" || strings.Contains(prompt, "PRIVATE-") || !strings.Contains(prompt, "Public posting") || !strings.Contains(prompt, "Fixture fact") || !strings.Contains(prompt, "A cover letter paragraph.") {
			t.Fatal("unexpected prompt scope")
		}
	}
	for _, bad := range []any{nil, []any{nil}, []string{" "}, "free text"} {
		f.completion.Data["paragraphs"] = bad
		if _, err := writeEmail(t.Context(), f, profile, exec, documentJob{}, TaskOptions{}); err == nil {
			t.Fatal("invalid model answer accepted")
		}
	}
}
