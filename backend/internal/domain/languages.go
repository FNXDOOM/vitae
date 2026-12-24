package domain

type Language struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Level string `json:"level"`
}

type ProfileLanguages struct {
	ProfileID string     `json:"profileId"`
	Revision  string     `json:"revision"`
	Items     []Language `json:"items"`
}

type LanguageEdit struct {
	Revision      string `json:"revision"`
	ConfirmShared bool   `json:"confirmShared"`
	Action        string `json:"action"`
	ID            string `json:"id,omitempty"`
	Name          string `json:"name,omitempty"`
	Level         string `json:"level,omitempty"`
}

func ValidLanguageLevel(level string) bool {
	switch level {
	case "NATIVE", "C2", "C1", "B2", "B1", "A2", "A1":
		return true
	}
	return false
}
