package ai

type extractedJobRaw struct {
	Company, Title, Role, Language, Location string
	Requirements                             []struct {
		Text, Kind string
		Years      *float64
		Skill      *string
		Language   *string
	} `json:"requirements"`
}

type jobMatchItem struct {
	Requirement   string
	Result        string
	Skill         *string
	ExperienceIDs []string
	Note          *string
	MustHave      bool
}

const servesRule = `Bullet and summary serves: which of the job's numbered requirements they serve. Use the requirement numbers, in order, only for requirements the text genuinely addresses. Return serves as numbers, not as requirements or skills. If nothing is served, use an empty array.`
