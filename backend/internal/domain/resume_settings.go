package domain

type ResumeSettings struct {
	ProfileID string      `json:"profileId"`
	Revision  string      `json:"revision"`
	ThemeID   string      `json:"themeId"`
	Language  string      `json:"language"`
	Fit       bool        `json:"fit"`
	Projects  int         `json:"projects"`
	Items     int         `json:"items"`
	Themes    []PDFChoice `json:"themes"`
	Languages []string    `json:"languages"`
}

// Omitted fields keep their exact stored value, including legacy languages.
type ResumeSettingsEdit struct {
	Revision string  `json:"revision"`
	ThemeID  *string `json:"themeId,omitempty"`
	Language *string `json:"language,omitempty"`
	Fit      *bool   `json:"fit,omitempty"`
	Projects *int    `json:"projects,omitempty"`
	Items    *int    `json:"items,omitempty"`
}
