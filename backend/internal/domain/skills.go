package domain

type ProfileSkill struct {
	Name  string `json:"name"`
	Group string `json:"group"`
}
type ProfileSkills struct {
	ProfileID string         `json:"profileId"`
	Revision  string         `json:"revision"`
	Items     []ProfileSkill `json:"items"`
}

type SkillOrder struct {
	ProfileSkills
	Order string `json:"order"`
}

type SkillOrderEdit struct {
	Revision  string `json:"revision"`
	Order     string `json:"order"`
	Positions []int  `json:"positions,omitempty"`
}
type SkillEdit struct {
	Action    string  `json:"action"`
	Revision  string  `json:"revision"`
	Name      *string `json:"name,omitempty"`
	Group     *string `json:"group,omitempty"`
	FromGroup *string `json:"fromGroup,omitempty"`
}
