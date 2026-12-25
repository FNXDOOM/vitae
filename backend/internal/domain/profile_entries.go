package domain

import "time"

type EntryKind string

const (
	Projects  EntryKind = "projects"
	Education EntryKind = "education"
)

type ProjectFields struct {
	Name     string   `json:"name"`
	Link     string   `json:"link"`
	Bullets  string   `json:"bullets"`
	SkillIDs []string `json:"skillIds"`
}

type EducationFields struct {
	Degree string `json:"degree"`
	School string `json:"school"`
	Notes  string `json:"notes"`
}

// ProfileEntry carries exactly one section's fields. The section is determined
// by the route. Neither ownership nor sort is accepted from the client.
type ProfileEntry struct {
	ID         string    `json:"id"`
	Revision   time.Time `json:"revision"`
	StartYear  *int      `json:"startYear"`
	StartMonth *int      `json:"startMonth"`
	EndYear    *int      `json:"endYear"`
	EndMonth   *int      `json:"endMonth"`
	Current    bool      `json:"current"`
	*ProjectFields
	*EducationFields
}

type ProfileEntryPage struct {
	ProfileID  string            `json:"profileId"`
	Items      []ProfileEntry    `json:"items"`
	NextCursor *string           `json:"nextCursor"`
	Skills     []ExperienceSkill `json:"skills,omitempty"`
}

type ProfileEntryCommand struct {
	Action   string
	Entry    *ProfileEntry
	SkillID  string
	Attached bool
	Name     string
}
