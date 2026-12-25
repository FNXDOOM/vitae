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
