package domain

import "time"

type ReplyEdit struct {
	EmailID  string `json:"emailId"`
	Revision string `json:"revision"`
	Body     string `json:"body"`
}

type ReplyDraft struct {
	ReplyEdit
	Subject string `json:"subject"`
	From    string `json:"from"`
}

// Only inbox headers carry an application ID. Conversation headers carry
// direction instead. Neither projection exposes message or provider IDs.
type SavedMailHeader struct {
	ApplicationID string    `json:"applicationId,omitempty"`
	Direction     string    `json:"direction,omitempty"`
	Subject       string    `json:"subject"`
	SentAt        time.Time `json:"sentAt"`
}

type InboxMessage struct {
	ID            string    `json:"id"`
	ApplicationID string    `json:"applicationId,omitempty"`
	From          string    `json:"from"`
	Subject       string    `json:"subject"`
	Body          string    `json:"body"`
	SentAt        time.Time `json:"sentAt"`
	Handled       bool      `json:"handled"`
	Revision      string    `json:"revision"`
}

type MailChange struct {
	SourceID            string     `json:"sourceId,omitempty"`
	SourceRevision      *time.Time `json:"sourceRevision,omitempty"`
	ID                  string     `json:"id"`
	ApplicationID       string     `json:"applicationId,omitempty"`
	ApplicationRevision *time.Time `json:"applicationRevision,omitempty"`
	Action              string     `json:"action"`
	Revision            string     `json:"revision"`
}
