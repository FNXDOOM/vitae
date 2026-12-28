package store

import (
	"sort"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type printLanguageLevel struct {
	name, level string
	share       int
}

type printResumeContent struct {
	name, headline, summary, skills, languages string
	contacts                                   []printContact
	columns                                    [][]ResumeSection
	languageLevels                             []printLanguageLevel
	photo                                      *string
}

func (doc *DocumentRenderContext) unit(id string) (string, bool) {
	for _, unit := range doc.Units {
		if unit.ID == id {
			return unit.Text, true
		}
	}
	return "", false
}

func defaultPrintSkills(skills []snapshotSkill) string {
	order := make([]snapshotSkill, 0, len(skills))
	for _, skill := range skills {
		if documentTrim(skill.Group) == "" {
			order = append(order, skill)
		}
	}
	for _, skill := range skills {
		if documentTrim(skill.Group) != "" {
			order = append(order, skill)
		}
	}
	var lines []string
	for len(order) > 0 {
		group := documentTrim(order[0].Group)
		var names []string
		remaining := order[:0]
		for _, skill := range order {
			if documentTrim(skill.Group) == group {
				names = append(names, skill.Name)
			} else {
				remaining = append(remaining, skill)
			}
		}
		prefix := ""
		if group != "" {
			prefix = group + ": "
		}
		lines = append(lines, prefix+strings.Join(names, " · "))
		order = remaining
	}
	return strings.Join(lines, "\n")
}

func (doc *DocumentRenderContext) contactItems(labels printLabels) []printContact {
	return doc.contactItemsForLinks(labels, doc.Layout.Sections.Links)
}

func (doc *DocumentRenderContext) contactItemsForLinks(labels printLabels, linkMode string) []printContact {
	basics := doc.Profile.Basics
	items := []printContact{{text: documentTrim(basics.Email)}, {text: documentTrim(basics.Phone)},
		{text: joinPrintNonEmpty([]string{basics.City, basics.Country}, ", ")}}
	for _, link := range basics.Links {
		href := printWebHref(link.URL)
		address := printDisplayLink(link.URL)
		text := address
		if !strings.EqualFold(linkMode, "address") && href != "" && documentTrim(link.Label) != "" {
			text = documentTrim(link.Label)
		}
		items = append(items, printContact{text: text, href: href, address: address})
	}
	if basics.ShowAge {
		if age, ok := printAge(basics.DOB, doc.printToday()); ok {
			items = append(items, printContact{text: labels.age(age)})
		}
	}
	for index := range items {
		if index < 3 && items[index].href == "" {
			items[index].href = printContactHref(items[index].text)
		}
	}
	filtered := items[:0]
	for _, item := range items {
		if item.text != "" {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func joinPrintNonEmpty(parts []string, separator string) string {
	values := make([]string, 0, len(parts))
	for _, part := range parts {
		if value := documentTrim(part); value != "" {
			values = append(values, value)
		}
	}
	return strings.Join(values, separator)
}

func printAge(dob string, today time.Time) (int, bool) {
	parsed, err := time.Parse("2006-01-02", dob)
	if err != nil {
		return 0, false
	}
	age := today.Year() - parsed.Year()
	if today.Month() < parsed.Month() || today.Month() == parsed.Month() && today.Day() < parsed.Day() {
		age--
	}
	return age, age >= 0 && age < 150
}

func (doc *DocumentRenderContext) printToday() time.Time {
	if !doc.today.IsZero() {
		return doc.today
	}
	if doc.Letter != nil {
		if value, err := time.Parse("2006-01-02", doc.Letter.Date); err == nil {
			return value
		}
	}
	return time.Now()
}

func newPrintResumeContent(doc *DocumentRenderContext) printResumeContent {
	labels := labelsForPrintLanguage(doc.Language)
	name := documentTrim(doc.Profile.Basics.Name)
	if name == "" {
		name = "Your name"
	}
	content := printResumeContent{name: name, headline: documentTrim(doc.Profile.Basics.Headline), photo: doc.Photo,
		summary: documentTrim(doc.Profile.Basics.Summary), skills: defaultPrintSkills(doc.Profile.Skills),
		languages: labels.languages(doc.Profile.Languages), columns: doc.resumeColumns(), contacts: doc.contactItems(labels)}
	if text, found := doc.unit("summary"); found {
		content.summary = documentTrim(text)
	}
	if text, found := doc.unit("skills"); found {
		content.skills = documentTrim(text)
	}
	if text, found := doc.unit("languages"); found {
		content.languages = documentTrim(text)
	}
	shares := map[string]int{"NATIVE": 5, "C2": 5, "C1": 4, "B2": 3, "B1": 2, "A2": 1, "A1": 1}
	for _, language := range doc.Profile.Languages {
		content.languageLevels = append(content.languageLevels, printLanguageLevel{language.Name, labels.levels[language.Level], shares[language.Level]})
	}
	if documentTrimOrUnit(doc, "languages") != content.languages {
		content.languageLevels = nil
	}
	return content
}

func documentTrimOrUnit(doc *DocumentRenderContext, id string) string {
	if text, found := doc.unit(id); found {
		return documentTrim(text)
	}
	return ""
}

func (doc *DocumentRenderContext) experienceByID(id string) (snapshotExperience, bool) {
	for _, entry := range doc.Profile.Experience {
		if entry.ID == id {
			return entry, true
		}
	}
	return snapshotExperience{}, false
}
func (doc *DocumentRenderContext) projectByID(id string) (snapshotProject, bool) {
	for _, entry := range doc.Profile.Projects {
		if entry.ID == id {
			return entry, true
		}
	}
	return snapshotProject{}, false
}
func (doc *DocumentRenderContext) educationByID(id string) (snapshotEducation, bool) {
	for _, entry := range doc.Profile.Education {
		if entry.ID == id {
			return entry, true
		}
	}
	return snapshotEducation{}, false
}
func (doc *DocumentRenderContext) certificationByID(id string) (snapshotCertification, bool) {
	for _, entry := range doc.Profile.Certifications {
		if entry.ID == id {
			return entry, true
		}
	}
	return snapshotCertification{}, false
}
func (doc *DocumentRenderContext) publicationByID(id string) (snapshotPublication, bool) {
	for _, entry := range doc.Profile.Publications {
		if entry.ID == id {
			return entry, true
		}
	}
	return snapshotPublication{}, false
}
func (doc *DocumentRenderContext) customByID(sectionID, itemID string) (snapshotCustomSection, snapshotCustomItem, bool) {
	for _, section := range doc.Profile.CustomSections {
		if section.ID != sectionID {
			continue
		}
		for _, item := range section.Items {
			if item.ID == itemID {
				return section, item, true
			}
		}
	}
	return snapshotCustomSection{}, snapshotCustomItem{}, false
}

func (doc *DocumentRenderContext) tailoredText(id, original string) string {
	if text, found := doc.unit(id); found {
		return keepPrintBold(text, original)
	}
	return original
}

// prepareBaseResume creates the unit sequence that the tailored renderer uses
// without changing its meaning. Profile settings own sorting; the base theme's
// layout and fit settings remain temporary to this render.
func (doc *DocumentRenderContext) prepareBaseResume() {
	profile := doc.Profile
	sort.SliceStable(profile.Experience, func(i, j int) bool {
		return snapshotEntryLess(profile.Experience[i].snapshotDateSpan, profile.Experience[j].snapshotDateSpan, profile.Experience[i].Sort, profile.Experience[j].Sort, doc.profileOrders.ExperienceOrder)
	})
	sort.SliceStable(profile.Projects, func(i, j int) bool {
		return snapshotEntryLess(profile.Projects[i].snapshotDateSpan, profile.Projects[j].snapshotDateSpan, profile.Projects[i].Sort, profile.Projects[j].Sort, doc.profileOrders.ProjectOrder)
	})
	sort.SliceStable(profile.Education, func(i, j int) bool {
		return snapshotEntryLess(profile.Education[i].snapshotDateSpan, profile.Education[j].snapshotDateSpan, profile.Education[i].Sort, profile.Education[j].Sort, doc.profileOrders.EducationOrder)
	})
	labels := labelsForPrintLanguage(doc.Language)
	doc.Units = nil
	doc.Units = append(doc.Units, documentTextUnit("summary", profile.Basics.Summary), documentTextUnit("skills", defaultPrintSkills(profile.Skills)), documentTextUnit("languages", labels.languages(profile.Languages)))
	for _, entry := range profile.Experience {
		doc.Units = append(doc.Units, documentTextUnit("experience:"+entry.ID, entry.Bullets))
	}
	for _, entry := range profile.Projects {
		doc.Units = append(doc.Units, documentTextUnit("project:"+entry.ID, entry.Bullets))
	}
	for _, entry := range profile.Education {
		doc.Units = append(doc.Units, documentTextUnit("education:"+entry.ID, entry.Notes))
	}
	for _, entry := range profile.Certifications {
		if entry.OnResumes && documentTrim(entry.Name) != "" {
			doc.Units = append(doc.Units, documentTextUnit("certification:"+entry.ID, entry.Name))
		}
	}
	for _, entry := range profile.Publications {
		if entry.OnResumes && documentTrim(entry.Citation) != "" {
			doc.Units = append(doc.Units, documentTextUnit("publication:"+entry.ID, entry.Citation))
		}
	}
	for _, section := range profile.CustomSections {
		if section.Format == "INLINE" {
			var lines []string
			for _, item := range section.Items {
				if item.OnResumes && documentTrim(item.Title) != "" {
					lines = append(lines, item.Title)
				}
			}
			if len(lines) > 0 {
				doc.Units = append(doc.Units, documentTextUnit("custom-inline:"+section.ID, strings.Join(lines, "\n")))
			}
			continue
		}
		for _, item := range section.Items {
			if item.OnResumes && (documentTrim(item.Title) != "" || section.Format == "ENTRIES" && documentTrim(item.Details) != "") {
				prefix := "custom-line:"
				text := item.Title
				if section.Format == "ENTRIES" {
					prefix, text = "custom-entry:", item.Details
				}
				doc.Units = append(doc.Units, documentTextUnit(prefix+item.ID, text))
			}
		}
	}
	doc.Profile = profile
	doc.FollowThemeLayout = new(bool)
	*doc.FollowThemeLayout = true
	doc.ResumeColumns = nil
}

func documentTextUnit(id, text string) domain.DocumentUnit {
	return domain.DocumentUnit{ID: id, Label: id, Text: text}
}

func printLanguageSample(doc *DocumentRenderContext, content printResumeContent) string {
	parts := []string{content.name, content.headline, content.summary}
	for _, id := range []string{"summary", "skills", "languages"} {
		if text, found := doc.unit(id); found {
			parts = append(parts, text)
		}
	}
	for _, entry := range doc.Profile.Experience {
		parts = append(parts, entry.Role, doc.tailoredText("experience:"+entry.ID, entry.Bullets))
	}
	for _, entry := range doc.Profile.Projects {
		parts = append(parts, entry.Name, doc.tailoredText("project:"+entry.ID, entry.Bullets))
	}
	for _, section := range doc.Profile.CustomSections {
		for _, item := range section.Items {
			parts = append(parts, item.Title, item.Details)
		}
	}
	return strings.Join(parts, " ")
}
