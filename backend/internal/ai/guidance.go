package ai

import (
	"encoding/json"
	"strings"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type GuidanceDefault struct {
	Version int
	Text    string
}

// Writing guidance is versioned independently of API behavior. User changes
// replace only their matching part and add +own to the resulting prompt version.
var guidanceDefaults = map[string]GuidanceDefault{
	"tailor-resume": {1, `- The summary: 2–3 sentences in the first person, without "I" at the start of every sentence.
- A role: 2–5 bullets. Lead with what this job cares about, keep each bullet to one line, and start with a verb.
- A project: 1–3 bullets, written like a role's: what was built and what it shows that this job cares about.
- Skills: the most relevant to this job first.
- Education: each entry's notes shortened or left empty.`},
	"write-cover-letter": {1, `- 3–4 paragraphs, about 200–300 words together.
- Open with why this role and this company, then the problem the job is there to solve and where the candidate has solved it before, and close by inviting a conversation, with where the candidate is based if it matters for the job.
- Where the job asks for something the profile doesn't have and it matters, say so honestly in a sentence and show how the candidate would close the gap.`},
	"write-email": {1, `- The email doesn't repeat the resume or the cover letter: it's a short, friendly note that gets them opened.
- The subject: clear, with the role and the candidate's name, e.g. "Application: Senior Product Designer, Jane Doe".
- Two or three short paragraphs, about 80–150 words together: the role the candidate is applying for, the one or two things that make them a strong fit for it (not a summary of the resume or the letter), that the resume and cover letter are attached, and that they'd be glad to talk.`},
	"regenerate-unit": {1, `- Keep the part's purpose and about its length, but phrase it differently from the current version, and don't repeat what other parts already say.
- A role gets 2–5 bullets and a project 1–3, each starting with a verb.
- An email's message has two or three short paragraphs, about 80–150 words together, on the role the candidate is applying for, what makes them a strong fit and that the resume and cover letter are attached. It doesn't repeat the cover letter.`},
	"refine-chat": {1, `- Change only what the request asks for.
- The reply: one or two friendly sentences.`},
	"answer-question": {1, "- Be brief: a few sentences, or a short list."},
	"write-message": {1, `- Under 150 words.
- A follow-up: short and friendly. Say when the application was sent and for which role, restate in one sentence why the candidate fits, and ask whether there's news. No pressure, no apology for writing.
- Accepting an offer: warm and brief. Thank them, and confirm the start date if the offer gives one.
- Asking whether there's room on the salary: polite, keen on the role, grounded in the posted range and what the candidate brings.
- Declining an offer: polite and warm. Thank them for their time and leave the door open, without a long explanation.`},
	"draft-reply": {1, "- One to three short paragraphs that answer every question the email asks, briefly and warmly."},
	"prepare-interview": {1, `- 4 to 6 things to do, each one short line that starts with a verb, e.g. "Prepare a payments story for the fintech gap".
- Where each comes from: 2 to 5 words.
- Build them from the job's requirements, the candidate's profile and the interview: a story for a strength the job asks for, an honest answer for a gap, questions to ask the people they'll meet, anything practical about the place or length.`},
	"daily-note": {1, `- One or two sentences, under 40 words.
- Warm. Speak to them directly ("you"). Encouraging and calm, never pushy or cheesy.`},
	"tone:WARM":             {1, "Personal and upbeat."},
	"tone:DIRECT":           {1, "Short sentences, straight to the point."},
	"tone:FORMAL":           {1, "Traditional and polished."},
	"creativity:FAITHFUL":   {1, "Stay close to the candidate's own wording; rephrase only where it makes things clearer."},
	"creativity:BALANCED":   {1, "Rephrase freely for clarity and relevance to this job, keeping every fact as it is."},
	"creativity:EXPRESSIVE": {1, "Write with personality and varied phrasing. Only the wording is free: the facts stay exactly as they are."},
	"house-style":           {1, "Never use em-dashes (—). Use a comma, colon, full stop or parentheses instead."},
	"letter-approach": {1, `The reader has the resume already, so the letter must not repeat it: it says what the resume can't, and gives them a reason to read the resume differently.
- Why this role, why this company and why now. Take the reasons from the posting, the profile and the candidate's facts; leave out a reason they don't back up rather than invent motives or facts about the company.
- The problem the candidate would be hired to solve, as the posting shows it.
- Above all, where the candidate has already solved that problem, or the closest one their profile shows: one or two specific stories (the challenge, the decisions made, the result, as far as the profile tells them) rather than a walk through their roles or a list of skills. What counts is having faced a similar challenge, not having held the right title.
- Keep it short and specific. The aim isn't a letter that reads as well written but one that makes the reader want to talk to the candidate, so skip stock phrases such as "I am writing to apply" or "I am passionate about".`},
}

type TaskOptions struct {
	Creativity string
	Strict     bool
	Language   string
	Guidance   map[string]string
}

func defaultTaskOptions(values map[string]string) TaskOptions {
	options := TaskOptions{Creativity: "BALANCED", Strict: true, Guidance: map[string]string{}}
	switch values["creativity"] {
	case "FAITHFUL", "BALANCED", "EXPRESSIVE":
		options.Creativity = values["creativity"]
	}
	if values["strict"] != "" {
		options.Strict = strings.EqualFold(values["strict"], "true")
	}
	options.Language = strings.TrimSpace(values["docLanguage"])
	// Future entries may have another shape. Decode only known keys and
	// preserve case so extension fields cannot override text or version.
	var custom domain.JSONObject
	if err := json.Unmarshal([]byte(values["guidance"]), &custom); err == nil {
		for key, raw := range custom {
			var fields domain.JSONObject
			var value domain.GuidanceOverride
			if _, known := guidanceDefaults[key]; known && json.Unmarshal(raw, &fields) == nil &&
				json.Unmarshal(fields["text"], &value.Text) == nil && json.Unmarshal(fields["from"], &value.From) == nil &&
				trim(value.Text) != "" && len(utf16.Encode([]rune(value.Text))) <= 4000 && value.From >= 1 {
				options.Guidance[key] = value.Text
			}
		}
	}
	return options
}

func guidanceFor(key string, options TaskOptions) string {
	if value := trim(options.Guidance[key]); value != "" {
		return value
	}
	return guidanceDefaults[key].Text
}

func guidanceForTask(task string, options TaskOptions) string {
	return "How to write it:\n" + guidanceFor(task, options)
}

var toneValues = map[string]struct{ Label, Description, SignOff string }{
	"WARM":   {"Warm", "Personal and upbeat.", "Warm regards,"},
	"DIRECT": {"Direct", "Short sentences, straight to the point.", "Best,"},
	"FORMAL": {"Formal", "Traditional and polished.", "Kind regards,"},
}

func toneRule(tone string, options TaskOptions) string {
	value, ok := toneValues[tone]
	if !ok {
		value = toneValues["WARM"]
	}
	return "Tone: " + value.Label + ". " + guidanceFor("tone:"+tone, options)
}

func toneSignOff(tone string) string {
	value, ok := toneValues[tone]
	if !ok {
		value = toneValues["WARM"]
	}
	return value.SignOff
}

func creativityRule(options TaskOptions) string {
	return guidanceFor("creativity:"+options.Creativity, options)
}

func writtenWith(version, instructions string, options TaskOptions) string {
	for key, text := range options.Guidance {
		trimmed := trim(text)
		if trimmed != "" && trimmed != trim(guidanceDefaults[key].Text) && strings.Contains(instructions, trimmed) {
			return version + "+own"
		}
	}
	return version
}
