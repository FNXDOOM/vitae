package domain

type MessageDraft struct {
	Kind    string `json:"kind"`
	To      string `json:"to"`
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

type ApplicationMessage struct {
	ApplicationID string        `json:"applicationId"`
	ProfileID     string        `json:"profileId"`
	Revision      string        `json:"revision,omitempty"`
	Draft         *MessageDraft `json:"draft,omitempty"`
}

type MessageDraftChange struct {
	Action   string
	Revision string
	Subject  *string
	Body     *string
}
