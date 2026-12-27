package store

// A model gives factors, not a final score. The engine weights them, applies
// explicit caps and emits the persisted breakdown independently of the model.
type RequirementAnswer struct {
	Text     string  `json:"text"`
	MustHave bool    `json:"mustHave"`
	Covered  bool    `json:"covered"`
	Evidence *string `json:"evidence"`
	Skill    *string `json:"skill,omitempty"`
}
type LevelAnswer struct {
	Value  float64 `json:"-"`
	Reason string  `json:"-"`
}
type FactorAnswers struct {
	Requirements []RequirementAnswer
	Work, Extra, Education LevelAnswer
	SeniorityFit string
	SeniorityReason string
	LocationFit string
	LocationReason string
	Thin bool
}
type FactorLine struct {
	Factor string  `json:"factor"`
	Points float64 `json:"points"`
	Max    int     `json:"max"`
	Reason string  `json:"reason"`
}
type ScoreCap struct {
	At     int    `json:"at"`
	Reason string `json:"reason"`
}
type ScoreBreakdown struct {
	Factors      []FactorLine        `json:"factors"`
	Cap          *ScoreCap           `json:"cap"`
	Requirements []RequirementAnswer `json:"requirements"`
}
type ScoreFit struct {
	Score     int             `json:"score"`
	Reasons   []string        `json:"reasons"`
	RedFlags  []string        `json:"redFlags"`
	Breakdown ScoreBreakdown  `json:"breakdown"`
}
