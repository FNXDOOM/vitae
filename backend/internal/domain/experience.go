package domain

import "time"

// ExperienceEdit deliberately excludes ordering, volunteering and skill links.
type ExperienceEdit struct {
	ID         string    `json:"id"`
	Revision   time.Time `json:"revision"`
	Role       string    `json:"role"`
	Company    string    `json:"company"`
	Location   string    `json:"location"`
	Descriptor string    `json:"descriptor"`
	Bullets    string    `json:"bullets"`
	StartYear  *int      `json:"startYear"`
	StartMonth *int      `json:"startMonth"`
	EndYear    *int      `json:"endYear"`
	EndMonth   *int      `json:"endMonth"`
	Current    bool      `json:"current"`
}

type Experience struct {
	ExperienceEdit
	Volunteering bool `json:"volunteering"`
}

type ExperiencePage struct {
	ProfileID  string       `json:"profileId"`
	Items      []Experience `json:"items"`
	NextCursor *string      `json:"nextCursor"`
}

type ExperienceSkill struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ExperienceDetails struct {
	ProfileID string            `json:"profileId"`
	Entry     Experience        `json:"entry"`
	SkillIDs  []string          `json:"skillIds"`
	Skills    []ExperienceSkill `json:"skills"`
}

// ExperienceCommand is the normalized input bound to a device receipt.
type ExperienceCommand struct {
	Action       string
	ID           string
	Revision     time.Time
	Volunteering bool
	Entry        *Experience
	SkillIDs     []string
	SkillID      string
	Attached     bool
	Name         string
}
