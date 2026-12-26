package domain

type ProfileManagement struct {
	ProfileID    string `json:"profileId"`
	Name         string `json:"name"`
	Revision     string `json:"revision"`
	Applications int    `json:"applications"`
	Searches     int    `json:"searches"`
	FallbackName string `json:"fallbackName"`
	CanDelete    bool   `json:"canDelete"`
}

type ProfileCommand struct {
	Action, Revision, Name string
	Levels                 *ProfileLevels
	Confirm                bool
}
