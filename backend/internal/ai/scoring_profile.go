package ai

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type scoringRole struct {
	Role     string   `json:"role"`
	Company  string   `json:"company"`
	About    string   `json:"about,omitempty"`
	Location string   `json:"location"`
	Dates    string   `json:"dates"`
	Bullets  []string `json:"bullets"`
	Skills   []string `json:"skillsUsed"`
}

type scoringCustomItem struct {
	Title    string   `json:"title,omitempty"`
	Subtitle string   `json:"subtitle,omitempty"`
	Dates    string   `json:"dates,omitempty"`
	Details  []string `json:"details,omitempty"`
	Plain    string   `json:"-"`
}

func (v scoringCustomItem) MarshalJSON() ([]byte, error) {
	if v.Plain != "" {
		return json.Marshal(v.Plain)
	}
	type normal scoringCustomItem
	return json.Marshal(normal(v))
}

func scoreDate(span DateSpan) string { return dateRange(span) }

func scoreFacts(profile *Profile) []string {
	var result []string
	for _, entry := range profile.Facts {
		if trimmed := trim(entry.Text); trimmed != "" {
			result = append(result, trimmed)
		}
	}
	return result
}

func scoreCitationLines(text string) []string {
	result := []string{}
	for _, line := range strings.Split(text, "\n") {
		line = trim(store.PlainCitation(line))
		if line != "" {
			result = append(result, line)
		}
	}
	return result
}

func scoreCustomEntries(profile *Profile, countsAs string) []any {
	entries := []any{}
	for _, section := range profile.CustomSections {
		if section.CountsAs != countsAs {
			continue
		}
		items := []any{}
		for _, item := range section.Items {
			if trim(item.Title) == "" && trim(item.Details) == "" {
				continue
			}
			if section.Format == "ENTRIES" {
				plain := scoringCustomItem{Title: item.Title, Subtitle: item.Subtitle, Dates: scoreDate(item.DateSpan), Details: scoreCitationLines(item.Details)}
				items = append(items, plain)
			} else if text := trim(store.PlainCitation(item.Title)); text != "" {
				items = append(items, scoringCustomItem{Plain: text})
			}
		}
		if len(items) > 0 {
			metadata := map[string]any{"section": section.Title, "items": items}
			entries = append(entries, metadata)
		}
	}
	return entries
}

func scoreLevels(from, to string) string {
	labels := map[string]string{"intern": "Internship", "junior": "Entry level", "mid": "Mid level", "senior": "Senior", "lead": "Lead or director"}
	if from == to {
		return labels[from]
	}
	return labels[from] + " to " + labels[to]
}

func scoreLanguageLevel(level string) string {
	return map[string]string{"NATIVE": "Native", "C2": "Fluent (C2)", "C1": "Advanced (C1)", "B2": "Upper intermediate (B2)", "B1": "Intermediate (B1)", "A2": "Elementary (A2)", "A1": "Beginner (A1)"}[level]
}

func scoringProfileState(execution store.MobileScoreExecution, source store.ScoreSource, now time.Time) (any, error) {
	profile, err := ParseProfile(source.Profile)
	if err != nil {
		return nil, err
	}
	skillNames := map[string]string{}
	for _, skill := range profile.Skills {
		skillNames[skill.ID] = skill.Name
	}
	skillNamesOf := func(ids []string) []string {
		names := []string{}
		for _, id := range ids {
			if skill, ok := skillNames[id]; ok {
				names = append(names, skill)
			}
		}
		return names
	}
	toRole := func(entry Experience) scoringRole {
		return scoringRole{Role: entry.Role, Company: entry.Company, About: trim(entry.Descriptor), Location: entry.Location, Dates: scoreDate(entry.DateSpan), Bullets: scoreCitationLines(entry.Bullets), Skills: skillNamesOf(entry.SkillIDs)}
	}
	workExperience := []scoringRole{}
	volunteering := []scoringRole{}
	paidProjects := []Experience{}
	for _, entry := range profile.Experience {
		if entry.Volunteering {
			volunteering = append(volunteering, toRole(entry))
		} else {
			workExperience = append(workExperience, toRole(entry))
			paidProjects = append(paidProjects, entry)
		}
	}
	projects := []any{}
	for _, entry := range profile.Projects {
		projects = append(projects, map[string]any{"name": entry.Name, "dates": scoreDate(entry.DateSpan), "bullets": scoreCitationLines(entry.Bullets), "skillsUsed": skillNamesOf(entry.SkillIDs)})
	}
	certifications := []any{}
	for _, entry := range profile.Certifications {
		if trim(entry.Name) == "" {
			continue
		}
		certificate := map[string]any{"name": entry.Name, "issuer": entry.Issuer, "obtained": datePart(entry.Year, entry.Month)}
		if entry.ExpiryYear != nil {
			certificate["validUntil"] = datePart(entry.ExpiryYear, entry.ExpiryMonth)
		}
		certifications = append(certifications, certificate)
	}
	publications := []string{}
	for _, entry := range profile.Publications {
		if trim(entry.Citation) != "" {
			publications = append(publications, trim(store.PlainCitation(entry.Citation)))
		}
	}
	degrees := []any{}
	for _, entry := range profile.Education {
		degrees = append(degrees, map[string]any{"degree": entry.Degree, "school": entry.School, "dates": scoreDate(entry.DateSpan), "notes": entry.Notes})
	}
	languages := []string{}
	for _, entry := range profile.Languages {
		languages = append(languages, entry.Name+": "+scoreLanguageLevel(entry.Level))
	}
	workplace := source.Workplace
	modes := []string{}
	for _, mode := range workplace.Modes {
		modes = append(modes, map[string]string{"ONSITE": "On-site", "HYBRID": "Hybrid", "REMOTE": "Remote"}[mode])
	}
	location := map[string]any{"livesIn": strings.Trim(strings.Join([]string{profile.Basics.City, profile.Basics.Country}, ", "), " ,"), "waysOfWorking": modes, "willingToMove": workplace.Relocate}
	if source.Levels.From == "" || source.Levels.To == "" {
		return nil, &ProviderError{Kind: ErrConfig}
	}
	nonRemote := false
	for _, mode := range workplace.Modes {
		if mode != "REMOTE" {
			nonRemote = true
		}
	}
	if nonRemote {
		location["onSiteOrHybrid"] = map[string]any{"withinKmOfHome": workplace.RadiusKM, "otherPlaces": workplace.OtherPlaces}
	}
	for _, mode := range workplace.Modes {
		if mode == "REMOTE" {
			if workplace.RemoteOpenTo == "countries" {
				countries := []string{}
				for _, country := range workplace.RemoteCountries {
					countries = append(countries, strings.ToUpper(country))
				}
				location["remoteForEmployersIn"] = countries
			} else {
				location["remoteForEmployersIn"] = map[string]string{"country": "Employers in my country", "anywhere": "Employers anywhere"}[workplace.RemoteOpenTo]
			}
		}
	}
	if workplace.Relocate && len(workplace.RelocatePlaces) > 0 {
		location["willingToMove"] = workplace.RelocatePlaces
	}
	otherWork := scoreCustomEntries(profile, "WORK_EXPERIENCE")
	work := map[string]any{"roles": workExperience}
	if len(otherWork) > 0 {
		work["otherWork"] = otherWork
	}
	candidate := map[string]any{"headline": profile.Basics.Headline, "summary": profile.Basics.Summary, "skills": []string{}, "languages": languages, "workExperience": work,
		"extraActivities": map[string]any{"projects": projects, "volunteering": volunteering, "certifications": certifications, "publications": publications, "otherActivities": scoreCustomEntries(profile, "EXTRA_ACTIVITIES")},
		"education":       map[string]any{"degrees": degrees}}
	if other := scoreCustomEntries(profile, "EDUCATION"); len(other) > 0 {
		candidate["education"].(map[string]any)["otherEducation"] = other
	}
	skills := []string{}
	for _, skill := range profile.Skills {
		skills = append(skills, skill.Name)
	}
	candidate["skills"] = skills
	if facts := scoreFacts(profile); len(facts) > 0 {
		candidate["factsAboutMe"] = facts
	}
	delete(location, "withinKmOfHome")
	delete(location, "otherPlaces")
	seniorRoles := []any{}
	for _, entry := range paidProjects {
		seniorRoles = append(seniorRoles, map[string]any{"role": entry.Role, "dates": scoreDate(entry.DateSpan)})
	}
	candidate["seniority"] = map[string]any{"levels": scoreLevels(source.Levels.From, source.Levels.To), "yearsOfPaidWork": math.Round(float64(scoreExperienceMonths(profile, now))/1.2) / 10, "roles": seniorRoles}
	candidate["location"] = location
	return candidate, nil
}

func scoreMonthIndex(year, month *float64, fallback int) int {
	monthNumber := fallback
	if month != nil {
		monthNumber = int(*month)
	}
	return int(*year)*12 + monthNumber - 1
}

func scoreExperienceMonths(profile *Profile, today time.Time) int {
	now := today.UTC().Year()*12 + int(today.UTC().Month()) - 1
	months := map[int]bool{}
	for _, entry := range profile.Experience {
		if entry.Volunteering || entry.StartYear == nil {
			continue
		}
		start := scoreMonthIndex(entry.StartYear, entry.StartMonth, 1)
		end := start
		switch {
		case entry.Current:
			end = now
		case entry.EndYear != nil:
			end = scoreMonthIndex(entry.EndYear, entry.EndMonth, 12)
		}
		for month := start; month <= end && month <= now; month++ {
			months[month] = true
		}
	}
	for _, section := range profile.CustomSections {
		if section.Format != "ENTRIES" || section.CountsAs != "WORK_EXPERIENCE" {
			continue
		}
		for _, entry := range section.Items {
			if entry.StartYear == nil {
				continue
			}
			start := scoreMonthIndex(entry.StartYear, entry.StartMonth, 1)
			end := start
			switch {
			case entry.Current:
				end = now
			case entry.EndYear != nil:
				end = scoreMonthIndex(entry.EndYear, entry.EndMonth, 12)
			}
			for month := start; month <= end && month <= now; month++ {
				months[month] = true
			}
		}
	}
	return len(months)
}
