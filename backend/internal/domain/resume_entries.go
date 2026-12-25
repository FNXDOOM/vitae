package domain

import "time"

const (
	Certifications EntryKind = "certifications"
	Publications   EntryKind = "publications"
)

type CertificationFields struct {
	Name         string `json:"name"`
	Issuer       string `json:"issuer"`
	CredentialID string `json:"credentialId"`
	Year         *int   `json:"year"`
	Month        *int   `json:"month"`
	ExpiryYear   *int   `json:"expiryYear"`
	ExpiryMonth  *int   `json:"expiryMonth"`
}

type PublicationFields struct {
	Citation string `json:"citation"`
}

// ResumeEntry has one set of section fields. Ordering is a separate command.
type ResumeEntry struct {
	ID        string    `json:"id"`
	Revision  time.Time `json:"revision"`
	Link      string    `json:"link"`
	OnResumes bool      `json:"onResumes"`
	*CertificationFields
	*PublicationFields
}

type ResumeEntryPage = OrderedEntryPage[ResumeEntry]

type OrderedEntryPage[T any] struct {
	ProfileID  string  `json:"profileId"`
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

type ResumeEntryCommand struct {
	Action      string
	Entry       *ResumeEntry
	PreviousIDs []string
	IDs         []string
}

type ResumeEntryWrite struct {
	Kind                EntryKind
	Token, Profile, Key string
	Command             ResumeEntryCommand
	Now                 time.Time
}
