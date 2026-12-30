package store

import (
	"strconv"
	"strings"
	"unicode"
)

// ResumeSection describes the body in reading order. The header, contact
// block and photo are separate. Empty overrides use the localized heading.
type ResumeSection struct {
	Key           string        `json:"key"`
	TitleOverride string        `json:"titleOverride"`
	Entries       []ResumeEntry `json:"entries"`
}

type ResumeEntry struct {
	ID     string   `json:"id"`
	Skills []string `json:"skills"`
}

func documentSpace(r rune) bool {
	return r == '\ufeff' || (r != '\u0085' && unicode.IsSpace(r))
}

func documentTrim(text string) string {
	return strings.TrimFunc(text, documentSpace)
}

func (doc *DocumentRenderContext) resumeColumns() [][]ResumeSection {
	layout := doc.Layout.Sections
	rows := doc.resumeEntries()
	side := map[string]bool{"skills": true, "languages": true}
	custom := []string{}
	for _, section := range doc.Profile.CustomSections {
		key := "custom:" + section.ID
		if len(rows[key]) > 0 {
			custom = append(custom, key)
			side[key] = section.Format == "INLINE"
		}
	}
	off := map[string]bool{}
	for _, key := range layout.Off {
		off[key] = true
	}
	style := doc.Layout.Theme.Layout
	split := *doc.FollowThemeLayout && (style == "SPLIT" || style == "SPLIT_END" || style == "COLUMNS")
	main, sidebar := []ResumeSection{}, []ResumeSection{}
	for _, key := range resumeOrder(layout.Order, custom) {
		entries, filled := rows[key]
		if !filled || off[key] {
			continue
		}
		section := ResumeSection{Key: key, Entries: entries}
		if layout.Titles != nil {
			section.TitleOverride = documentTrim((*layout.Titles)[key])
		}
		if split && side[key] {
			sidebar = append(sidebar, section)
		} else {
			main = append(main, section)
		}
	}
	if !split {
		if len(main) == 0 {
			return [][]ResumeSection{}
		}
		return [][]ResumeSection{main}
	}
	if style == "SPLIT_END" {
		return [][]ResumeSection{main, sidebar}
	}
	return [][]ResumeSection{sidebar, main}
}

// Restore missing built-ins after their usual predecessor before filtering
// hidden or empty sections. New custom sections precede references.
func resumeOrder(saved, custom []string) []string {
	seen := map[string]bool{}
	order := []string{}
	for _, key := range saved {
		if !seen[key] {
			order = append(order, key)
			seen[key] = true
		}
	}
	at := 0
	for _, key := range builtInSectionOrder {
		if seen[key] {
			at = 0
			for order[at] != key {
				at++
			}
		} else {
			order = append(order, "")
			copy(order[at+1:], order[at:])
			order[at] = key
		}
		at++
	}
	result := []string{}
	for _, key := range order {
		if key == "references" {
			for _, id := range custom {
				if !seen[id] {
					result = append(result, id)
					seen[id] = true
				}
			}
		}
		result = append(result, key)
	}
	return result
}

type resumeTarget struct {
	key, id   string
	skills    []string
	needsText bool
}

func (profile *snapshotProfile) resumeTargets() map[string]resumeTarget {
	targets := map[string]resumeTarget{}
	for _, entry := range profile.Experience {
		key := "experience"
		if entry.Volunteering {
			key = "volunteering"
		}
		targets["experience:"+entry.ID] = resumeTarget{key, entry.ID, entry.SkillIDs, false}
	}
	for _, entry := range profile.Projects {
		targets["project:"+entry.ID] = resumeTarget{"projects", entry.ID, entry.SkillIDs, false}
	}
	for _, entry := range profile.Education {
		targets["education:"+entry.ID] = resumeTarget{key: "education", id: entry.ID}
	}
	for _, entry := range profile.Certifications {
		targets["certification:"+entry.ID] = resumeTarget{key: "certifications", id: entry.ID, needsText: true}
	}
	for _, entry := range profile.Publications {
		targets["publication:"+entry.ID] = resumeTarget{key: "publications", id: entry.ID, needsText: true}
	}
	for _, section := range profile.CustomSections {
		key := "custom:" + section.ID
		if section.Format == "INLINE" {
			targets["custom-inline:"+section.ID] = resumeTarget{key: key}
			continue
		}
		prefix := "custom-entry:"
		if section.Format == "LINES" {
			prefix = "custom-line:"
		}
		for _, item := range section.Items {
			targets[prefix+item.ID] = resumeTarget{key: key, id: item.ID, needsText: section.Format == "LINES"}
		}
	}
	return targets
}

// Units determine inclusion and order, even when the profile has since
// changed its defaults. References alone come directly from the profile.
func (doc *DocumentRenderContext) resumeEntries() map[string][]ResumeEntry {
	profile := &doc.Profile
	targets := profile.resumeTargets()
	rows := map[string][]ResumeEntry{}
	if doc.Layout.IncludeReferences {
		for _, ref := range profile.References {
			rows["references"] = append(rows["references"], ResumeEntry{ref.ID, []string{}})
		}
	}
	names := map[string]string{}
	for _, skill := range profile.Skills {
		names[skill.ID] = skill.Name
	}
	for _, unit := range doc.Units {
		switch unit.ID {
		case "summary", "skills", "languages":
			if documentTrim(unit.Text) != "" {
				rows[unit.ID] = []ResumeEntry{}
			}
			continue
		}
		item, ok := targets[unit.ID]
		if !ok || (item.needsText && documentTrim(unit.Text) == "") {
			continue
		}
		if strings.HasPrefix(unit.ID, "custom-inline:") {
			for _, line := range strings.Split(unit.Text, "\n") {
				if documentTrim(line) != "" {
					rows[item.key] = append(rows[item.key], ResumeEntry{strconv.Itoa(len(rows[item.key])), []string{}})
				}
			}
			continue
		}
		rows[item.key] = append(rows[item.key], ResumeEntry{item.id, doc.Layout.entrySkillNames(unit.ID, item.skills, names)})
	}
	return rows
}

func (layout *DocumentLayout) entrySkillNames(unit string, ids []string, names map[string]string) []string {
	show := layout.EntrySkills
	if override := layout.Sections.EntrySkills; override != nil {
		show = *override
	}
	result := []string{}
	if !show || len(ids) == 0 {
		return result
	}
	if choices := layout.Sections.SkillsOf; choices != nil {
		if selected, ok := (*choices)[unit]; ok {
			allowed := map[string]bool{}
			for _, id := range ids {
				allowed[id] = true
			}
			ids = nil
			for _, id := range selected {
				if allowed[id] {
					ids = append(ids, id)
					delete(allowed, id)
				}
			}
		}
	}
	for _, id := range ids {
		if name, ok := names[id]; ok {
			result = append(result, name)
		}
	}
	return result
}
