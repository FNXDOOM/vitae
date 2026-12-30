package ai

import (
	"strings"
	"testing"
)

func TestMessagePrompt(t *testing.T) {
	profile := &Profile{}
	profile.Basics.Name = "Alex"
	profile.Basics.Headline = "Designer"
	profile.Basics.Summary = "I make tools."
	var e DocumentExecution
	e.Message.Recipient = "PRIVATE@example.invalid"
	e.Message.Sent = "Mon 2 Nov"
	e.Message.Salary = "100"
	e.Message.Posted = "90"
	e.Message.Start = "1 Jan 2027"
	e.Facts = []string{"Example fact"}
	job, err := parseDocumentJob([]byte(`{"requirements":[{"text":"Design tools"}]}`), []byte(`{"items":[{"requirement":"PRIVATE"}]}`), "PRIVATE")
	if err != nil {
		t.Fatal(err)
	}
	f := &writingFixture{completion: CompletionResponse{Data: map[string]any{"subject": " Hello ", "body": " Text "}}}
	for kind, want := range map[string]string{"follow-up": "A follow-up", "accept": "An acceptance", "more": "room on the salary", "decline": "A decline"} {
		e.Message.Command.Kind = kind
		result, err := writeMessage(t.Context(), f, profile, e, job, TaskOptions{})
		if err != nil || result.Subject != "Hello" || result.Body != "Text" || result.PromptVersion != "write-message@2" || !strings.Contains(f.prompt.System, want) {
			t.Fatal(kind, err)
		}
		prompt := f.prompt.Messages[0].Content
		if strings.Contains(prompt, "PRIVATE") || !strings.Contains(prompt, "Alex, Designer. I make tools.") || !strings.Contains(prompt, "Design tools") || !strings.Contains(prompt, "Mon 2 Nov") || !strings.Contains(prompt, "Example fact") || strings.Contains(prompt, "salary 100, starting 1 Jan 2027. The posting said: 90.") != (kind != "follow-up") {
			t.Fatal("incorrect context", kind)
		}
	}
}
