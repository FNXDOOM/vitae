package domain

import "time"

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
