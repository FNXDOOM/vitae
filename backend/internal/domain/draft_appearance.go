package domain

type DraftAppearance struct {
	ProfileID     string      `json:"profileId"`
	ApplicationID string      `json:"applicationId"`
	Revision      string      `json:"revision"`
	Themes        []PDFChoice `json:"themes"`
	ThemeID       string      `json:"themeId"`
	Mixed         bool        `json:"mixed"`
	Resume        bool        `json:"resume"`
	Photo         string      `json:"photo"`
	Layout        string      `json:"layout"`
}

type DraftAppearanceEdit struct {
	Revision string  `json:"revision"`
	ThemeID  *string `json:"themeId,omitempty"`
	Photo    *string `json:"photo,omitempty"`
	Layout   *string `json:"layout,omitempty"`
}
