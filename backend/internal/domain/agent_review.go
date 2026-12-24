package domain

import "time"

type AgentCandidate struct {
	CandidateID string    `json:"candidateId"`
	Revision    time.Time `json:"revision"`
	Title       string    `json:"title"`
	Company     string    `json:"company"`
	Excerpt     string    `json:"excerpt"`
	Score       int       `json:"score"`
	Pending     bool      `json:"pending"`
}

type AgentDocuments struct {
	ProfileID           string                          `json:"profileId"`
	CandidateID         string                          `json:"candidateId"`
	ApplicationID       string                          `json:"applicationId"`
	Revision            time.Time                       `json:"revision"`
	ApplicationRevision time.Time                       `json:"applicationRevision"`
	Documents           map[DocumentKind][]DocumentUnit `json:"documents"`
}

type AgentDraft struct {
	CandidateID         string    `json:"candidateId"`
	ApplicationID       string    `json:"applicationId"`
	Revision            time.Time `json:"revision"`
	ApplicationRevision time.Time `json:"applicationRevision"`
	Title               string    `json:"title"`
	Company             string    `json:"company"`
	Place               string    `json:"place"`
	Source              string    `json:"source"`
	Excerpt             string    `json:"excerpt"`
	Documents           int       `json:"documents"`
}
