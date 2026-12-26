package domain

type AskedSkills struct {
	ProfileID string       `json:"profileId"`
	Revision  string       `json:"revision"`
	Postings  int          `json:"postings"`
	Items     []AskedSkill `json:"items"`
	Roles     []AskedRole  `json:"roles"`
}

type AskedSkill struct {
	Key       string   `json:"key"`
	Name      string   `json:"name"`
	Count     int      `json:"count"`
	Covered   bool     `json:"covered"`
	Companies []string `json:"companies"`
}

type AskedRole struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	PromptKey string `json:"promptKey"`
}

type AskedSkillEdit struct {
	Revision, Action, Key, RoleID, Did string
	On                                 bool
}
