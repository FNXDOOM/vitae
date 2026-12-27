package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type documentJob struct {
	Details  extractedJobRaw
	Match    []jobMatchItem
	RawMatch json.RawMessage
	Posting  string
}

func parseDocumentJob(rawExtracted, rawMatch json.RawMessage, posting string) (documentJob, error) {
	job := documentJob{Posting: posting}
	if len(rawExtracted) != 0 && string(rawExtracted) != "null" {
		if err := json.Unmarshal(rawExtracted, &job.Details); err != nil {
			return documentJob{}, fmt.Errorf("%s: extracted job", ErrInvalidOutput)
		}
	}
	var match struct{ Items []jobMatchItem }
	if json.Unmarshal(rawMatch, &match) == nil {
		job.Match = match.Items
	}
	job.RawMatch = append([]byte(nil), rawMatch...)
	return job, nil
}

func (job documentJob) requirements() []string {
	values := []string{}
	if len(job.Match) > 0 {
		for _, item := range job.Match {
			if text := trim(item.Requirement); text != "" {
				values = append(values, text)
			}
		}
	} else {
		for _, item := range job.Details.Requirements {
			if text := trim(item.Text); text != "" {
				values = append(values, text)
			}
		}
	}
	return values
}

func (job documentJob) forResume() string {
	details := map[string]any{
		"company": job.Details.Company, "title": job.Details.Title,
		"role": job.Details.Role, "language": job.Details.Language,
		"location": job.Details.Location,
	}
	if len(job.Match) > 0 {
		details["match"] = map[string]any{"items": job.Match}
	} else {
		details["requirements"] = job.Details.Requirements
	}
	values := []string{string(marshalIndent(details))}
	for index, requirement := range job.requirements() {
		values = append(values, fmt.Sprintf("%d. %s", index+1, requirement))
	}
	return strings.Join(values, "\n")
}

func (job documentJob) extracted() *Extracted {
	value := Extracted{
		Company: optional(job.Details.Company), Title: optional(job.Details.Title),
		Role: optional(job.Details.Role), Location: optional(job.Details.Location),
		Language: optional(job.Details.Language),
	}
	for _, requirement := range job.Details.Requirements {
		value.Requirements = append(value.Requirements, struct{ Text string }{Text: requirement.Text})
	}
	return &value
}

func optional(value string) *string {
	value = trim(value)
	if value == "" {
		return nil
	}
	return &value
}

func tailoredAnswerComplete(ctx context.Context, provider Provider, profile *Profile, execution DocumentExecution, job documentJob, options TaskOptions, preferences ResumePreferences) (DocumentAnswer, error) {
	instructions := joinPrompt(
		`You tailor a candidate's resume to one job, as JSON.

- summary: the candidate as this job would see them.
- roles: every role from the profile, by id, with its bullets, volunteering too.
- projects: every project from the profile, by id, with its bullets.
- skills: the candidate's own skills. Copy their names exactly; you may leave out ones that don't help.
- education: every entry by id, with its notes.
- The profile's certifications, publications and otherSections go on the resume word for word, so don't answer with them; the summary may mention them.
- Each bullet is {"text", "serves"}, and summaryServes is the summary's serves.`,
		servesRule, guidanceForTask("tailor-resume", options), truthfulness(options.Strict),
		candidateFacts(profile, execution.Facts), creativityRule(options), languageRule(options.Language),
		untrustedPostingRule, guidanceFor("house-style", options),
	)
	response, err := provider.Complete(ctx, CompletionRequest{
		Task: "tailor-resume", System: instructions, SchemaName: "tailored_resume",
		Messages: []ChatMessage{{Role: "user", Content: joinPrompt("The candidate's profile:\n"+profileForPrompt(profile), "The job:\n"+job.forResume(), applicationFacts(execution.Facts))}},
		Schema:   tailoredResumeSchema(), Creativity: options.Creativity,
	})
	if err != nil {
		return DocumentAnswer{}, err
	}
	answer, err := decodeStructured[tailoredAnswer](response)
	if err != nil {
		return DocumentAnswer{}, err
	}
	language := languageForDocument(execution, options, job.Details.Language)
	units := assembleResume(profile, answer, language, preferences, job.requirements())
	if options.Strict {
		units = guardUnits(units, guardSources(profile, job.extracted(), job.Posting, execution.Facts, time.Now().UTC()))
	}
	return DocumentAnswer{Units: units, Trimmed: preferences.Trimmed, ThemeID: preferences.ThemeID, PromptVersion: writtenWith("tailor-resume@11", instructions, options)}, nil
}

type tailoredAnswer struct {
	Summary       string              `json:"summary"`
	SummaryServes *[]int              `json:"summaryServes,omitempty"`
	Roles         []structuredBullets `json:"roles"`
	Projects      []structuredBullets `json:"projects"`
	Skills        []string            `json:"skills"`
	Education     []structuredNotes   `json:"education"`
}

type structuredBullets struct {
	ID      string           `json:"id"`
	Bullets []tailoredBullet `json:"bullets"`
}
type structuredNotes struct{ ID, Notes string }

type tailoredBullet struct {
	Text   string `json:"text"`
	Serves *[]int `json:"serves,omitempty"`
}

func (bullet *tailoredBullet) UnmarshalJSON(data []byte) error {
	var text string
	if json.Unmarshal(data, &text) == nil {
		bullet.Text = text
		return nil
	}
	type plain tailoredBullet
	var parsed plain
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fmt.Errorf("%s: role bullet", ErrInvalidOutput)
	}
	*bullet = tailoredBullet(parsed)
	return nil
}

func tailoredResumeSchema() json.RawMessage {
	stringSchema := map[string]any{"type": "string"}
	stringArray := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	indexArray := map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "nullable": true}
	objectBullets := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"text"},
		"properties": map[string]any{"text": stringSchema, "serves": indexArray},
	}
	bullet := map[string]any{"anyOf": []any{stringSchema, objectBullets}}
	entry := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"id", "bullets"},
		"properties": map[string]any{"id": stringSchema, "bullets": map[string]any{"type": "array", "items": bullet}},
	}
	notes := map[string]any{
		"type": "object", "additionalProperties": false, "required": []string{"id", "notes"},
		"properties": map[string]any{"id": stringSchema, "notes": stringSchema},
	}
	return mustJSON(map[string]any{
		"type": "object", "additionalProperties": false,
		"required": []string{"summary", "roles", "projects", "skills", "education"},
		"properties": map[string]any{
			"summary": stringSchema, "summaryServes": indexArray,
			"roles":     map[string]any{"type": "array", "items": entry},
			"projects":  map[string]any{"type": "array", "items": entry},
			"skills":    stringArray,
			"education": map[string]any{"type": "array", "items": notes},
		},
	})
}

func assembleResume(profile *Profile, answer tailoredAnswer, language string, preferences ResumePreferences, required []string) []domain.DocumentUnit {
	roles, projects, notes := map[string][]tailoredBullet{}, map[string][]tailoredBullet{}, map[string]string{}
	for _, entry := range answer.Roles {
		roles[entry.ID] = entry.Bullets
	}
	for _, entry := range answer.Projects {
		projects[entry.ID] = entry.Bullets
	}
	for _, entry := range answer.Education {
		notes[entry.ID] = entry.Notes
	}
	units := profileUnitValues(profile, language)
	for index := range units {
		unit := &units[index]
		switch {
		case unit.ID == "summary":
			unit.Text = trim(answer.Summary)
			if answer.SummaryServes != nil {
				if values := servedIndexes(*answer.SummaryServes, required); len(values) > 0 {
					serves := []domain.DocumentUnitServes{{Line: firstLine(unit.Text), Requirements: values}}
					unit.Serves = &serves
				}
			}
		case strings.HasPrefix(unit.ID, "experience:"):
			unit.Text = chooseBullets(unit.ID, roles, unit.Text, required, unit)
		case strings.HasPrefix(unit.ID, "project:"):
			unit.Text = chooseBullets(unit.ID, projects, unit.Text, required, unit)
		case unit.ID == "skills":
			unit.Text = strings.Join(selectedSkillLines(profile.Skills, answer.Skills, preferences.KeepSkillOrder), "\n")
		case strings.HasPrefix(unit.ID, "education:"):
			if value, exists := notes[strings.TrimPrefix(unit.ID, "education:")]; exists {
				unit.Text = trim(value)
			}
		}
		if strings.HasPrefix(unit.ID, "experience:") || strings.HasPrefix(unit.ID, "project:") || strings.HasPrefix(unit.ID, "custom-entry:") {
			unit.Text = store.CleanGeneratedText(unit.ID, unit.Text)
		}
	}
	return units
}

func chooseBullets(id string, found map[string][]tailoredBullet, fallback string, requirements []string, unit *domain.DocumentUnit) string {
	key := id[strings.IndexByte(id, ':')+1:]
	values, ok := found[key]
	if !ok {
		for _, line := range textLines(fallback) {
			values = append(values, tailoredBullet{Text: line})
		}
	}
	lines := []string{}
	serves := []domain.DocumentUnitServes{}
	for _, value := range values {
		value.Text = trim(value.Text)
		if value.Text == "" {
			continue
		}
		lines = append(lines, value.Text)
		if value.Serves != nil {
			if mapped := servedIndexes(*value.Serves, requirements); len(mapped) > 0 {
				serves = append(serves, domain.DocumentUnitServes{Line: firstLine(value.Text), Requirements: mapped})
			}
		}
	}
	if len(serves) == 0 {
		unit.Serves = nil
	} else {
		unit.Serves = &serves
	}
	return strings.Join(lines, "\n")
}

func normalizeName(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(trim(value)), " "))
}

func selectedSkillLines(all []Skill, names []string, manual bool) []string {
	selected := map[string]Skill{}
	for _, skill := range all {
		selected[normalizeName(skill.Name)] = skill
	}
	result, seen := []Skill{}, map[string]bool{}
	appendSkill := func(skill Skill) {
		if seen[normalizeName(skill.Name)] {
			return
		}
		seen[normalizeName(skill.Name)] = true
		result = append(result, skill)
	}
	if manual {
		for _, skill := range all {
			for _, name := range names {
				if normalizeName(name) == normalizeName(skill.Name) {
					appendSkill(skill)
				}
			}
		}
	} else {
		for _, name := range names {
			if skill, exists := selected[normalizeName(name)]; exists {
				appendSkill(skill)
			}
		}
	}
	return groupedSkillLines(result)
}

func groupedSkillLines(skills []Skill) []string {
	remaining := append([]Skill(nil), skills...)
	lines := []string{}
	for len(remaining) > 0 {
		group := remaining[0].Group
		names := []string{}
		next := []Skill{}
		for _, item := range remaining {
			if item.Group == group {
				names = append(names, trim(item.Name))
			} else {
				next = append(next, item)
			}
		}
		line := strings.Join(names, " · ")
		if group != "" && len(lines) > 0 {
			line = group + ": " + line
		}
		lines = append(lines, line)
		remaining = next
	}
	return lines
}

func firstLine(text string) string {
	if index := strings.IndexByte(text, '\n'); index >= 0 {
		text = text[:index]
	}
	return trim(text)
}

func languageForDocument(execution DocumentExecution, options TaskOptions, extracted string) string {
	if execution.Language != "" {
		return execution.Language
	}
	if options.Language != "" {
		return options.Language
	}
	if extracted != "" {
		return extracted
	}
	return "English"
}
