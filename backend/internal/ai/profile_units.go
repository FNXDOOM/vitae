package ai

import (
	"encoding/json"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type ProfileSectionLayout struct {
	Order    []string             `json:"order,omitempty"`
	Off      []string             `json:"off,omitempty"`
	WithRefs *bool                `json:"withReferences,omitempty"`
	Titles   *map[string]string   `json:"titles,omitempty"`
	SkillsOf *map[string][]string `json:"skillsOf,omitempty"`
}

func resumeWithoutOff(profile *Profile, sections ProfileSectionLayout) *Profile {
	copy, _ := ParseProfile(mustJSON(profile))
	off := map[string]bool{}
	for _, value := range sections.Off {
		off[value] = true
	}
	if off["education"] {
		copy.Education = []Education{}
	}
	if off["projects"] {
		copy.Projects = []Project{}
	}
	if off["certifications"] {
		copy.Certifications = []Certification{}
	}
	if off["publications"] {
		copy.Publications = []Publication{}
	}
	if off["experience"] || off["volunteering"] {
		remaining := []Experience{}
		for _, entry := range copy.Experience {
			if off["experience"] && !entry.Volunteering || off["volunteering"] && entry.Volunteering {
				continue
			}
			remaining = append(remaining, entry)
		}
		copy.Experience = remaining
	}
	remaining := []CustomSection{}
	for _, section := range copy.CustomSections {
		if !off["custom:"+section.ID] {
			remaining = append(remaining, section)
		}
	}
	copy.CustomSections = remaining
	return copy
}

func mustJSON(value any) []byte {
	data, _ := json.Marshal(value)
	return data
}

func profileUnitValues(profile *Profile, language string) []domain.DocumentUnit {
	labelsFor := languageLabelsFor(language)
	heading := func(key, fallback string) string {
		if text := labelsFor[key]; text != "" {
			return text
		}
		return fallback
	}
	units := []domain.DocumentUnit{{ID: "summary", Label: heading("profile", "Summary"), Text: profile.Basics.Summary}}
	for _, entry := range profile.Experience {
		label := entry.Company + " role"
		if entry.Volunteering {
			label = entry.Company + " volunteering"
		}
		units = append(units, domain.DocumentUnit{ID: "experience:" + entry.ID, Label: label, Text: entry.Bullets})
	}
	for _, entry := range profile.Projects {
		name := entry.Name
		if name == "" {
			name = "Untitled"
		}
		units = append(units, domain.DocumentUnit{ID: "project:" + entry.ID, Label: name + " project", Text: entry.Bullets})
	}
	units = append(units, domain.DocumentUnit{ID: "skills", Label: heading("skills", "Skills"), Text: strings.Join(orderedSkillLines(profile.Skills), "\n")})
	for _, entry := range profile.Education {
		label := entry.Degree
		if label == "" {
			label = entry.School
		}
		units = append(units, domain.DocumentUnit{ID: "education:" + entry.ID, Label: label, Text: entry.Notes})
	}
	for _, entry := range profile.Certifications {
		if entry.OnResumes && trim(entry.Name) != "" {
			units = append(units, domain.DocumentUnit{ID: "certification:" + entry.ID, Label: trim(entry.Name), Text: trim(entry.Name)})
		}
	}
	for _, entry := range profile.Publications {
		if entry.OnResumes && trim(entry.Citation) != "" {
			units = append(units, domain.DocumentUnit{ID: "publication:" + entry.ID, Label: publicationLabel(entry.Citation), Text: trim(entry.Citation)})
		}
	}
	for _, section := range profile.CustomSections {
		for _, unit := range customSectionUnits(section) {
			units = append(units, unit)
		}
	}
	languages := store.ResolveLanguageLabels(language)
	input := make([]struct{ Name, Level string }, 0, len(profile.Languages))
	for _, entry := range profile.Languages {
		input = append(input, struct{ Name, Level string }{entry.Name, entry.Level})
	}
	units = append(units, domain.DocumentUnit{ID: "languages", Label: heading("languages", "Languages"), Text: languages.Languages(input)})
	return units
}

func orderedSkillLines(skills []Skill) []string {
	result := []string{}
	seen := map[string]bool{}
	for pass := 0; pass < 2; pass++ {
		for _, skill := range skills {
			if trim(skill.Group) == "" && pass != 0 || trim(skill.Group) != "" && pass != 1 {
				continue
			}
			key := strings.ToLower(trim(skill.Name))
			if key == "" || seen[key] {
				continue
			}
			seen[key] = true
			result = append(result, trim(skill.Name))
		}
	}
	return result
}

func visibleCustomItem(format string, item CustomItem) bool {
	return item.OnResumes && (trim(item.Title) != "" || format == "ENTRIES" && trim(item.Details) != "")
}

func customSectionUnits(section CustomSection) []domain.DocumentUnit {
	units := []domain.DocumentUnit{}
	if section.Format == "INLINE" {
		lines := []string{}
		for _, item := range section.Items {
			if !item.OnResumes {
				continue
			}
			if trim(item.Title) != "" {
				lines = append(lines, trim(item.Title))
			}
		}
		if len(lines) == 0 {
			return units
		}
		return append(units, domain.DocumentUnit{ID: "custom-inline:" + section.ID, Label: trim(section.Title), Text: strings.Join(lines, "\n")})
	}
	for _, item := range section.Items {
		if !visibleCustomItem(section.Format, item) {
			continue
		}
		label, text, prefix := store.CitationExcerpt(item.Title), trim(item.Title), "custom-line:"
		if section.Format == "ENTRIES" {
			prefix = "custom-entry:"
			label, text = trim(item.Title), trim(item.Details)
		}
		if label == "" {
			label = trim(section.Title)
		}
		units = append(units, domain.DocumentUnit{ID: prefix + item.ID, Label: label, Text: text})
	}
	return units
}

func publicationLabel(citation string) string {
	excerpt := store.CitationExcerpt(citation)
	if excerpt == "" {
		excerpt = "Untitled"
	}
	return `Publication "` + excerpt + `"`
}

func languageLabelsFor(name string) map[string]string {
	return store.ResolveLanguageLabels(name).Headings
}
