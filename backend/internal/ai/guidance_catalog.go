package ai

import (
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// Expose only the editable wording, never a rendered prompt or job context.
func GuidanceCatalog() []domain.GuidanceItem {
	items := []domain.GuidanceItem{}
	add := func(group, key, name, about string) {
		d := guidanceDefaults[key]
		items = append(items, domain.GuidanceItem{Group: group, Key: key, Name: name, About: about, Version: d.Version, Own: d.Text})
	}
	add("prompts", "tailor-resume", "Résumé", "Tailor a résumé to a posting.")
	add("prompts", "write-cover-letter", "Cover letter", "Write a letter or change its tone or language.")
	add("prompts", "write-email", "Application email", "Draft a message to accompany your documents.")
	add("prompts", "regenerate-unit", "Rewrite a part", "Rewrite one part of a résumé, letter or email.")
	add("prompts", "refine-chat", "Document changes", "Refine documents through the application conversation.")
	add("prompts", "answer-question", "Answers in Ask", "Answer questions about a job.")
	add("prompts", "write-message", "Follow-ups and offers", "Draft a follow-up or respond to an offer.")
	add("prompts", "draft-reply", "Employer replies", "Draft an inbox reply in the legacy workflow.")
	add("prompts", "prepare-interview", "Interview checklist", "Prepare for an interview.")
	add("prompts", "daily-note", "Daily note", "Write the dashboard note in the legacy workflow.")
	for _, tone := range []string{"WARM", "DIRECT", "FORMAL"} {
		add("shared", "tone:"+tone, toneValues[tone].Label+" tone", "Letters, emails and replies using this tone.")
	}
	for _, level := range []string{"Faithful", "Balanced", "Expressive"} {
		add("shared", "creativity:"+strings.ToUpper(level), "Creativity: "+level, "Writing with this creativity setting.")
	}
	add("shared", "house-style", "House style", "Wording shared across writing tasks.")
	add("shared", "letter-approach", "Cover letter approach", "Letters and individual letter paragraphs.")
	return items
}
