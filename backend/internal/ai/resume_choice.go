package ai

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf16"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

var resumeWordPattern = regexp.MustCompile(`[\p{L}\p{N}][\p{L}\p{N}+#]*(?:[.-][\p{L}\p{N}+#]+)*`)
var jsSuffix = regexp.MustCompile(`\\\.js\b`)
var skillSpace = regexp.MustCompile(`[\s\p{Z}\x{feff}]+`)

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
		length := len(utf16.Encode([]rune(word)))
		if length < 3 && (word != strings.ToUpper(word) || strings.IndexFunc(word, unicode.IsLetter) < 0) {
			continue
		}
		word = strings.ToLower(word)
		if resumeStopWords[word] {
			continue
		}
		if length > 3 && strings.HasSuffix(word, "s") && !strings.HasSuffix(word, "ss") {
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
	mentioned := make(map[string]bool)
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
			if seen[skill] {
				continue
			}
			seen[skill] = true
			if _, ok := mentioned[skill]; !ok {
				mentioned[skill] = mentionsPhrase(everything, skill)
			}
			if mentioned[skill] {
				score += 4
			}
		}
		return score
	}
}

func mentionsPhrase(text, skill string) bool {
	skill = strings.TrimSpace(skill)
	if len(utf16.Encode([]rune(skill))) < 2 {
		return false
	}
	value := regexp.QuoteMeta(strings.ToLower(skill))
	// Only the first literal ".js" suffix has an optional dot.
	if loc := jsSuffix.FindStringIndex(value); loc != nil {
		value = value[:loc[0]] + `\.?js` + value[loc[1]:]
	}
	value = skillSpace.ReplaceAllString(value, `[\s\p{Z}\x{feff}-]?`)
	found, err := regexp.Compile(`(?i)(^|[^\p{L}\p{N}+#])` + value + `($|[^\p{L}\p{N}+#])`)
	return err == nil && found.MatchString(text)
}

func bestProjects(projects []Project, limit int, score func(string, []string) int, names map[string]string) map[string]bool {
	result := map[string]bool{}
	if limit <= 0 || len(projects) <= limit {
		for _, entry := range projects {
			result[entry.ID] = true
		}
		return result
	}
	type rank struct {
		id     string
		weight int
	}
	ranked := make([]rank, len(projects))
	for i, p := range projects {
		ranked[i] = rank{p.ID, score(p.Name+"\n"+p.Bullets, idsNames(p.SkillIDs, names))}
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		return ranked[i].weight > ranked[j].weight
	})
	for _, entry := range ranked[:limit] {
		result[entry.id] = true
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
		if visibleCustomItem(section.Format, entry) {
			items = append(items, entry)
		}
	}
	section.Items = items
	if section.Format == "INLINE" || limit <= 0 || len(items) <= limit {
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
			if visibleCustomItem(section.Format, entry) && !keeping[entry.ID] {
				left["custom-entry:"+entry.ID] = true
				left["custom-line:"+entry.ID] = true
			}
		}
	}
	chosen.CustomSections = custom
	trimmed := []domain.TrimmedEntry{}
	for index, unit := range profileUnitValues(source, "English") {
		if left[unit.ID] {
			u, i, less := unit, index, true
			trimmed = append(trimmed, domain.TrimmedEntry{Kind: "unit", Unit: &u, Index: &i, LessRelevant: &less})
		}
	}
	return chosen, trimmed
}
