package ai

import (
	"context"
	"unicode/utf16"
)

const answerFormat = `You answer a candidate's question about one job they're applying for, in plain text.

- Answer from the candidate's profile, the job posting and what they tell you for this application, nothing else. Never claim they have experience, skills or credentials the profile doesn't show.
- When the answer isn't in them, say so plainly, and what the candidate could find out or add to their profile.
- You don't change their resume, cover letter or email here. If they ask for a change, say they can switch to Change and ask there.
- A list has one "- " line per point.`

func answerQuestion(ctx context.Context, provider Provider, profile *Profile, execution DocumentExecution, job documentJob, options TaskOptions) (DocumentAnswer, error) {
	instructions := joinPrompt(answerFormat, guidanceForTask("answer-question", options), languageRule(options.Language), untrustedPostingRule, guidanceFor("house-style", options))
	var posting string
	if trim(job.Posting) != "" {
		units := utf16.Encode([]rune(job.Posting))
		posting = "The posting as pasted:\n" + string(utf16.Decode(units[:min(len(units), 20000)]))
	}
	messages := []ChatMessage{
		{Role: "user", Content: joinPrompt("The candidate's profile:\n"+profileForPrompt(profile), "The job:\n"+jobForPrompt(job.extracted()), posting, applicationFacts(execution.Facts))},
		{Role: "assistant", Content: "Understood. What would you like to know?"},
	}
	for _, turn := range execution.Conversation {
		messages = append(messages, ChatMessage{Role: turn.Role, Content: turn.Text})
	}
	messages = append(messages, ChatMessage{Role: "user", Content: execution.Request})
	response, err := provider.Complete(ctx, CompletionRequest{Task: "answer-question", System: instructions, Messages: messages, Creativity: "FAITHFUL", MaxTokens: 800})
	if err != nil {
		return DocumentAnswer{}, err
	}
	return DocumentAnswer{Reply: trim(response.Text), PromptVersion: writtenWith("answer-question@2", instructions, options)}, nil
}
