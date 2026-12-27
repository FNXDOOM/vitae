package ai

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

type Profile struct {
	Basics struct {
		Name     string `json:"name"`
		Headline string `json:"headline"`
		Email    string `json:"email"`
		Phone    string `json:"phone"`
		DOB      string `json:"dob"`
		Address  string `json:"address"`
		City     string `json:"city"`
		Country  string `json:"country"`
		Summary  string `json:"summary"`
		ShowAge  bool   `json:"showAge"`
		Links    []struct {
			Label string `json:"label"`
			URL   string `json:"url"`
		} `json:"links"`
	} `json:"basics"`
	Skills         []Skill         `json:"skills"`
	Languages      []Language      `json:"languages"`
	Experience     []Experience    `json:"experience"`
	Projects       []Project       `json:"projects"`
	Education      []Education     `json:"education"`
	Certifications []Certification `json:"certifications"`
	Publications   []Publication   `json:"publications"`
	CustomSections []CustomSection `json:"customSections"`
	References     []Reference     `json:"references"`
	Facts          []ProfileFact   `json:"facts"`
}

type Skill struct{ ID, Name, Group string }
type Language struct{ Name, Level string }
type ProfileFact struct{ ID, Text string }
type Reference struct{ ID, Name, Relation, Company string }
type DateSpan struct {
	StartYear  *float64 `json:"startYear"`
	StartMonth *float64 `json:"startMonth"`
	EndYear    *float64 `json:"endYear"`
	EndMonth   *float64 `json:"endMonth"`
	Current    bool     `json:"current"`
}
type Experience struct {
	ID, Role, Company, Location, Descriptor string
	Volunteering                            bool   `json:"volunteering"`
	Bullets                                 string `json:"bullets"`
	DateSpan
	SkillIDs []string `json:"skillIds"`
}
type Project struct {
	ID, Name, Link, Bullets string
	DateSpan
	SkillIDs []string `json:"skillIds"`
}
type Education struct {
	ID, Degree, School, Notes string
	DateSpan
}
type Certification struct {
	ID, Name, Issuer                     string
	Year, Month, ExpiryYear, ExpiryMonth *float64
	CredentialID                         string `json:"credentialId"`
	Link                                 string
	OnResumes                            bool `json:"onResumes"`
}
type Publication struct {
	ID, Citation, Link string
	OnResumes          bool `json:"onResumes"`
}
type CustomSection struct {
	ID, Title, Format, CountsAs string
	Items                       []CustomItem `json:"items"`
}
type CustomItem struct {
	ID, Title, Subtitle, Details, Link string
	OnResumes                          bool `json:"onResumes"`
	DateSpan
}

func ParseProfile(raw json.RawMessage) (*Profile, error) {
	var profile Profile
	if err := json.Unmarshal(raw, &profile); err != nil {
		return nil, fmt.Errorf("decode generation profile: %w", err)
	}
	if profile.Skills == nil {
		profile.Skills = []Skill{}
	}
	if profile.Languages == nil {
		profile.Languages = []Language{}
	}
	if profile.Experience == nil {
		profile.Experience = []Experience{}
	}
	if profile.Projects == nil {
		profile.Projects = []Project{}
	}
	if profile.Education == nil {
		profile.Education = []Education{}
	}
	if profile.Certifications == nil {
		profile.Certifications = []Certification{}
	}
	if profile.Publications == nil {
		profile.Publications = []Publication{}
	}
	if profile.CustomSections == nil {
		profile.CustomSections = []CustomSection{}
	}
	if profile.References == nil {
		profile.References = []Reference{}
	}
	if profile.Facts == nil {
		profile.Facts = []ProfileFact{}
	}
	for i := range profile.CustomSections {
		if profile.CustomSections[i].Items == nil {
			profile.CustomSections[i].Items = []CustomItem{}
		}
	}
	return &profile, nil
}

func trim(text string) string {
	return strings.TrimFunc(text, func(r rune) bool { return r == '\ufeff' || unicode.IsSpace(r) })
}

func levelName(level string) string {
	switch level {
	case "NATIVE":
		return "Native"
	case "C2":
		return "C2: Proficient"
	case "C1":
		return "C1: Advanced"
	case "B2":
		return "B2: Upper Intermediate"
	case "B1":
		return "B1: Intermediate"
	case "A2":
		return "A2: Elementary"
	case "A1":
		return "A1: Beginner"
	default:
		return "Level not specified"
	}
}

func datePart(year, month *float64) string {
	if year == nil {
		return ""
	}
	if month != nil {
		months := []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
		index := int(*month) - 1
		if index >= 0 && index < len(months) {
			return fmt.Sprintf("%s %d", months[index], int(*year))
		}
	}
	return fmt.Sprintf("%d", int(*year))
}

func dateRange(span DateSpan) string {
	parts := make([]string, 0, 2)
	if start := datePart(span.StartYear, span.StartMonth); start != "" {
		parts = append(parts, start)
	}
	if span.Current {
		parts = append(parts, "Present")
	} else if end := datePart(span.EndYear, span.EndMonth); end != "" {
		parts = append(parts, end)
	}
	return strings.Join(parts, " - ")
}

func factTexts(profile *Profile) []string {
	facts := []string{}
	for _, fact := range profile.Facts {
		if text := trim(fact.Text); text != "" {
			facts = append(facts, text)
		}
	}
	return facts
}
