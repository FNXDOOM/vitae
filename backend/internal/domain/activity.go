package domain

import "time"

type Activity struct {
	RequirementsCheck string           `json:"requirementsCheck,omitempty"`
	ApplicationID     string           `json:"applicationId"`
	ProfileID         string           `json:"profileId"`
	Revision          time.Time        `json:"revision"`
	Events            []StageEvent     `json:"events"`
	Notes             []PrivateNote    `json:"notes"`
	Rounds            []InterviewRound `json:"rounds"`
	NextRound         int              `json:"nextRound,omitempty"`
	HistoryAfter      string           `json:"historyAfter,omitempty"`
	Offer             *OfferView       `json:"offer,omitempty"`
	Match             []MatchItem      `json:"match,omitempty"`
	SkillRoles        []SkillRole      `json:"skillRoles,omitempty"`
}

type SkillRole struct {
	Handle string `json:"handle"`
	Label  string `json:"label"`
}

type SkillAddition struct {
	Index    *int   `json:"index"`
	Name     string `json:"name"`
	Role     string `json:"role,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

type MatchItem struct {
	Addable     string `json:"addable,omitempty"`
	Requirement string `json:"requirement"`
	Result      string `json:"result"`
	Note        string `json:"note,omitempty"`
	MustHave    *bool  `json:"mustHave,omitempty"`
	KnownGapID  string `json:"knownGapId,omitempty"`
}

type OfferView struct {
	PostedSalary string      `json:"postedSalary"`
	ID           string      `json:"id,omitempty"`
	Revision     *time.Time  `json:"revision,omitempty"`
	Terms        *OfferTerms `json:"terms,omitempty"`
}

// A missing field must never silently clear a previously saved term.
type OfferTerms struct {
	Salary    *string `json:"salary"`
	Holidays  *string `json:"holidays"`
	Office    *string `json:"office"`
	StartDate *string `json:"startDate"`
	DecideBy  *string `json:"decideBy"`
}

type StageEvent struct {
	From string    `json:"from"`
	To   string    `json:"to"`
	At   time.Time `json:"at"`
}

type PrivateNote struct {
	ID       string    `json:"id"`
	Text     string    `json:"text"`
	Created  time.Time `json:"created"`
	Revision time.Time `json:"revision"`
}

type InterviewRound struct {
	Prep     []PrepItem `json:"prep,omitempty"`
	ID       string     `json:"id"`
	Round    int        `json:"round"`
	At       *time.Time `json:"at"`
	Minutes  *int       `json:"minutes"`
	Place    string     `json:"place"`
	People   string     `json:"people"`
	Text     string     `json:"text"`
	Revision time.Time  `json:"revision"`
}

const MaxPrepItems = 100

type PrepItem struct {
	Text   string     `json:"text"`
	Why    string     `json:"why"`
	Done   bool       `json:"done"`
	DoneAt *time.Time `json:"doneAt"`
}

type ActivityChange struct {
	Skill        *SkillAddition `json:"skill,omitempty"`
	Offer        *OfferTerms    `json:"offer,omitempty"`
	Details      *RoundDetails  `json:"details,omitempty"`
	Kind         string         `json:"kind"`
	ID           string         `json:"id"`
	Text         string         `json:"text"`
	Revision     time.Time      `json:"revision"`
	ItemRevision *time.Time     `json:"itemRevision"`
	// Optional fields stay out of the existing command receipt encoding.
	Created *time.Time `json:"created,omitempty"`
	Index   *int       `json:"index,omitempty"`
	Done    *bool      `json:"done,omitempty"`
}

type RoundDetails struct {
	Place  *string `json:"place"`
	People *string `json:"people"`
	// Zero explicitly clears the optional duration.
	Minutes *int `json:"minutes"`
}
