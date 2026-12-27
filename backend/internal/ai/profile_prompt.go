package ai

import (
	"encoding/json"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type promptProfile struct {
	Name           string   `json:"name"`
	Headline       string   `json:"headline"`
	BasedIn        string   `json:"basedIn"`
	Summary        string   `json:"summary"`
	Facts          []string `json:"factsAboutMe,omitempty"`
	Skills         []string `json:"skills"`
	Languages      []string `json:"languages"`
	Experience     []any    `json:"experience"`
	Projects       []any    `json:"projects"`
	Education      []any    `json:"education"`
	Certifications []any    `json:"certifications,omitempty"`
	Publications   []string `json:"publications,omitempty"`
	OtherSections  []any    `json:"otherSections,omitempty"`
}

func profileForPrompt(profile *Profile) string {
	skillsByID := make(map[string]string, len(profile.Skills))
	result := promptProfile{
		Name: profile.Basics.Name, Headline: profile.Basics.Headline,
		BasedIn: basedIn(profile), Summary: profile.Basics.Summary,
		Facts: factTexts(profile), Skills: []string{}, Languages: []string{},
		Experience: []any{}, Projects: []any{}, Education: []any{}, Certifications: []any{}, Publications: []string{},
	}
	for _, skill := range profile.Skills {
		skillsByID[skill.ID] = skill.Name
		result.Skills = append(result.Skills, skill.Name)
	}
	for _, language := range profile.Languages {
		result.Languages = append(result.Languages, language.Name+": "+levelName(language.Level))
	}
	for _, entry := range profile.Experience {
		item := map[string]any{
			"id": entry.ID, "role": entry.Role, "company": entry.Company, "location": entry.Location,
			"dates": dateRange(entry.DateSpan), "bullets": bulletLines(entry.Bullets), "skillsUsed": skillNames(entry.SkillIDs, skillsByID),
		}
		if descriptor := trim(entry.Descriptor); descriptor != "" {
			item["about"] = descriptor
		}
		if entry.Volunteering {
			item["volunteering"] = true
		}
		result.Experience = append(result.Experience, item)
	}
	for _, entry := range profile.Projects {
		result.Projects = append(result.Projects, map[string]any{
			"id": entry.ID, "name": entry.Name, "dates": dateRange(entry.DateSpan),
			"bullets": bulletLines(entry.Bullets), "skillsUsed": skillNames(entry.SkillIDs, skillsByID),
		})
	}
	for _, entry := range profile.Education {
		result.Education = append(result.Education, map[string]any{
			"id": entry.ID, "degree": entry.Degree, "school": entry.School,
			"dates": dateRange(entry.DateSpan), "notes": entry.Notes,
		})
	}
	for _, entry := range profile.Certifications {
		if !entry.OnResumes {
			continue
		}
		item := map[string]any{"name": entry.Name, "issuer": entry.Issuer, "obtained": datePart(entry.Year, entry.Month)}
		if entry.ExpiryYear != nil {
			item["validUntil"] = datePart(entry.ExpiryYear, entry.ExpiryMonth)
		}
		result.Certifications = append(result.Certifications, item)
	}
	for _, entry := range profile.Publications {
		if entry.OnResumes {
			result.Publications = append(result.Publications, store.PlainCitation(entry.Citation))
		}
	}
	for _, section := range profile.CustomSections {
		items := []any{}
		for _, item := range section.Items {
			if !item.OnResumes {
				continue
			}
			if section.Format == "ENTRIES" {
				details := []string{}
				for _, line := range strings.Split(item.Details, "\n") {
					if line = trim(line); line != "" {
						details = append(details, line)
					}
				}
				items = append(items, map[string]any{"title": item.Title, "subtitle": item.Subtitle, "dates": dateRange(item.DateSpan), "details": details})
			} else {
				items = append(items, store.PlainCitation(item.Title))
			}
		}
		if section.Format == "ENTRIES" || len(items) > 0 {
			result.OtherSections = append(result.OtherSections, map[string]any{"title": section.Title, "items": items})
		}
	}
	encoded, _ := json.MarshalIndent(result, "", "  ")
	return string(encoded)
}

func basedIn(profile *Profile) string {
	parts := []string{}
	if profile.Basics.City != "" {
		parts = append(parts, profile.Basics.City)
	}
	if profile.Basics.Country != "" {
		parts = append(parts, profile.Basics.Country)
	}
	return strings.Join(parts, ", ")
}

func skillNames(ids []string, byID map[string]string) []string {
	result := []string{}
	for _, id := range ids {
		if byID[id] != "" {
			result = append(result, byID[id])
		}
	}
	return result
}

func bulletLines(text string) []string {
	result := []string{}
	for _, line := range strings.Split(text, "\n") {
		if line = store.PlainCitation(line); line != "" {
			result = append(result, line)
		}
	}
	return result
}

type Extracted struct {
	Title, Company, Role, Location, Mode, Salary, Language *string
	Requirements                                           []struct{ Text string } `json:"requirements"`
}

func parseExtracted(raw json.RawMessage) *Extracted {
	var result Extracted
	if len(raw) != 0 && string(raw) != "null" {
		_ = json.Unmarshal(raw, &result)
	}
	if result.Requirements == nil {
		result.Requirements = []struct{ Text string }{}
	}
	return &result
}

func jobForPrompt(extracted *Extracted) string {
	requirements := []string{}
	for _, requirement := range extracted.Requirements {
		requirements = append(requirements, requirement.Text)
	}
	encoded, _ := json.MarshalIndent(struct {
		Title        *string  `json:"title"`
		Company      *string  `json:"company"`
		Role         *string  `json:"role"`
		Location     *string  `json:"location"`
		Requirements []string `json:"requirements"`
	}{extracted.Title, extracted.Company, extracted.Role, extracted.Location, requirements}, "", "  ")
	return string(encoded)
}

func applicationFacts(facts []string) string {
	if len(facts) == 0 {
		return ""
	}
	lines := []string{"What the candidate tells you for this application:"}
	for _, fact := range facts {
		lines = append(lines, "- "+fact)
	}
	return strings.Join(lines, "\n")
}

func candidateFacts(profile *Profile, facts []string) string {
	if len(factTexts(profile))+len(facts) == 0 {
		return ""
	}
	return "The candidate's facts (factsAboutMe in the profile, and what they tell you for this application) are true and come from them. Use the ones that help with this job, in your own words and where they fit, rather than listing them; leave out the rest. When they say what to emphasise or how to come across, do that within the facts."
}

func truthfulness(strict bool) string {
	if !strict {
		return "Stay truthful to the candidate's profile and what they tell you. You may draw reasonable conclusions from it, but never invent employers, job titles, dates or credentials."
	}
	return "Use only facts that are in the candidate's profile or that they tell you. Never invent or embellish an employer, job title, date, duration, number, percentage, metric, skill, tool, degree, certificate or award, and never claim experience the profile doesn't show. You may choose, reorder, shorten, rephrase and emphasise what's there. When the job asks for something the profile doesn't have, leave it out rather than stretch the truth."
}

func languageRule(language string) string {
	if language == "" {
		return "Write everything in the same language as the job posting."
	}
	return "Write everything in " + language + "."
}

func joinPrompt(parts ...string) string {
	result := []string{}
	for _, part := range parts {
		if part != "" {
			result = append(result, part)
		}
	}
	return strings.Join(result, "\n\n")
}

func ownText(units []domain.DocumentUnit) string {
	result := []string{}
	for _, unit := range units {
		if unit.Unverified == nil || len(*unit.Unverified) == 0 {
			result = append(result, unit.Text)
		}
	}
	return strings.Join(result, "\n")
}

func withoutPrivateParts(units []domain.DocumentUnit) []domain.DocumentUnit {
	result := make([]domain.DocumentUnit, 0, len(units))
	for _, unit := range units {
		if unit.ID != "sender" && unit.ID != "date" && unit.ID != "signature" {
			result = append(result, unit)
		}
	}
	return result
}
