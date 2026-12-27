package domain

import "time"

type AgentDecision struct {
	ProfileID, CandidateID, ApplicationID string
	Revision, ApplicationRevision         time.Time
	Decision, IdempotencyKey              string
}

// Match the exact strings sent by Go to the signed Next review handler.
func (d AgentDecision) Receipt(token string) (string, string, error) {
	key, err := mobileJSONHash([]string{"agent-review", token, d.IdempotencyKey})
	if err != nil {
		return "", "", err
	}
	hash, err := mobileJSONHash([]any{d.ProfileID, d.CandidateID, d.ApplicationID, d.Revision.UTC(), d.ApplicationRevision.UTC(), d.Decision})
	return key, "agent-review:" + hash, err
}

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
