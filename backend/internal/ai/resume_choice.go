package ai

import (
	"regexp"
	"sort"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

var resumeWordPattern = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}+#]*(?:[.-][\p{L}\p{N}+#]+)*`)

var resumeStopWords = stopWordSet("the and for with from that this these those you your our are was were will can have has had not but all any who what when where which while into over more most than then them they their there here also about such via per der die das den dem des und oder für mit von aus bei nach ist sind war wird werden ein eine einen einem einer auf als auch wir sie ihr ihre uns nicht sowie durch über unter zum zur het een van voor met naar bij zijn dat deze die wij jij ons als ook niet les des une pour avec dans sur par est sont nous vous votre notre que qui aux los las una para con por del que como sus nos más")

func stopWordSet(text string) map[string]bool {
	result := map[string]bool{}
	for _, value := range strings.Fields(text) {
		result[value] = true
	}
	return result
}

func wordsOf(text string) []string {
	result := []string{}
	for _, word := range resumeWordPattern.FindAllString(text, -1) {
		if len(word) < 3 && word != strings.ToUpper(word) {
			continue
		}
		word = strings.ToLower(word)
		if resumeStopWords[word] {
			continue
		}
		if len(word) > 3 && strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") {
			word = strings.TrimSuffix(word, "s")
		}
		result = append(result, word)
	}
	return result
}

func resumeScorer(job documentJob) func(string, []string) int {
	askedParts := []string{job.Details.Title, job.Details.Role, strings.Join(job.requirements(), "\n")}
	asked := wordsOf(strings.Join(askedParts, "\n"))
	weights := map[string]int{}
	for _, word := range wordsOf(job.Posting) {
		weights[word] = 1
	}
	for _, word := range asked {
		weights[word] = 3
	}
	everything := strings.Join(askedParts, "\n") + "\n" + job.Posting
	return func(text string, skills []string) int {
		score := 0
		seen := map[string]bool{}
		for _, word := range wordsOf(text) {
			if !seen[word] {
				score += weights[word]
				seen[word] = true
			}
		}
		seen = map[string]bool{}
		for _, skill := range skills {
			if !seen[skill] && mentionsPhrase(everything, skill) {
				score += 4
				seen[skill] = true
			}
		}
		return score
	}
}

func mentionsPhrase(text, skill string) bool {
	if strings.TrimSpace(skill) == "" || len(strings.TrimSpace(skill)) < 2 {
		return false
	}
	value := regexp.QuoteMeta(strings.ToLower(strings.TrimSpace(skill)))
	value = regexp.MustCompile(`\\\.(?=js\b)`).ReplaceAllString(value, `\\.?`)
	value = regexp.MustCompile(`\s+`).ReplaceAllString(value, `[\s-]?`)
	found, _ := regexp.Compile(`(?i)(^|[^\p{L}\p{N}+#])` + value + `($|[^\p{L}\p{N}+#])`)
	return found.MatchString(text)
}

func bestProjects(projects []Project, limit int, score func(string, []string) int, names map[string]string) map[string]bool {
	result := map[string]bool{}
	if limit == 0 || len(projects) <= limit {
		for _, entry := range projects {
			result[entry.ID] = true
		}
		return result
	}
	ranked := append([]Project(nil), projects...)
	sort.SliceStable(ranked, func(i, j int) bool {
		return score(ranked[i].Name+"\n"+ranked[i].Bullets, idsNames(ranked[i].SkillIDs, names)) > score(ranked[j].Name+"\n"+ranked[j].Bullets, idsNames(ranked[j].SkillIDs, names))
	})
	for _, entry := range ranked[:limit] {
		result[entry.ID] = true
	}
	return result
}

func idsNames(ids []string, names map[string]string) []string {
	result := []string{}
	for _, id := range ids {
		if names[id] != "" {
			result = append(result, names[id])
		}
	}
	return result
}

func chosenCustom(section CustomSection, limit int, score func(string, []string) int) (CustomSection, map[string]bool) {
	keeping := map[string]bool{}
	items := []CustomItem{}
	for _, entry := range section.Items {
		if entry.OnResumes {
			items = append(items, entry)
		}
	}
	section.Items = items
	if section.Format == "INLINE" || limit == 0 || len(items) <= limit {
		for _, entry := range items {
			keeping[entry.ID] = true
		}
		return section, keeping
	}
	ranked := append([]CustomItem(nil), items...)
	sort.SliceStable(ranked, func(i, j int) bool {
		textA := ranked[i].Title
		textB := ranked[j].Title
		if section.Format == "ENTRIES" {
			textA += "\n" + ranked[i].Subtitle + "\n" + ranked[i].Details
			textB += "\n" + ranked[j].Subtitle + "\n" + ranked[j].Details
		}
		return score(textA, nil) > score(textB, nil)
	})
	for _, entry := range ranked[:limit] {
		keeping[entry.ID] = true
	}
	chosen := []CustomItem{}
	for _, entry := range items {
		if keeping[entry.ID] {
			chosen = append(chosen, entry)
		}
	}
	section.Items = chosen
	return section, keeping
}

// ChooseResume selects all projects and custom items independently of model
// choice. An item's Put-back refers to the full profile's own unit/position.
func ChooseResume(profile *Profile, job documentJob, preferences ResumePreferences) (*Profile, []domain.TrimmedEntry) {
	source := resumeWithoutOff(profile, preferences.Sections)
	chosen, _ := ParseProfile(mustJSON(source))
	names := map[string]string{}
	for _, skill := range chosen.Skills {
		names[skill.ID] = skill.Name
	}
	score := resumeScorer(job)
	projects := bestProjects(chosen.Projects, preferences.ProjectsLimit, score, names)
	left := map[string]bool{}
	projectsRemaining := []Project{}
	for _, entry := range chosen.Projects {
		if projects[entry.ID] {
			projectsRemaining = append(projectsRemaining, entry)
		} else {
			left["project:"+entry.ID] = true
		}
	}
	chosen.Projects = projectsRemaining
	custom := []CustomSection{}
	for _, section := range chosen.CustomSections {
		selected, keeping := chosenCustom(section, preferences.ItemsLimit, score)
		custom = append(custom, selected)
		for _, entry := range section.Items {
			if !entry.OnResumes || !keeping[entry.ID] {
				left["custom-entry:"+entry.ID] = true
				left["custom-line:"+entry.ID] = true
			}
		}
	}
	chosen.CustomSections = custom
	trimmed := []domain.TrimmedEntry{}
	for index, unit := range profileUnitValues(profile, "English") {
		if left[unit.ID] {
			u, i, less := unit, index, true
			trimmed = append(trimmed, domain.TrimmedEntry{Kind: "unit", Unit: &u, Index: &i, LessRelevant: &less})
		}
	}
	return chosen, trimmed
}
