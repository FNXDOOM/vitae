package domain

type ProfilePhoto struct {
	ProfileID string `json:"profileId"`
	Revision  string `json:"revision"`
	Src       string `json:"src"`
	OnResumes bool   `json:"onResumes"`
}

type PhotoEdit struct {
	Revision      string  `json:"revision"`
	Action        string  `json:"action"`
	ConfirmShared bool    `json:"confirmShared"`
	Src           *string `json:"src,omitempty"`
	OnResumes     *bool   `json:"onResumes,omitempty"`
	RemovalKey    string  `json:"removalKey,omitempty"`
}
