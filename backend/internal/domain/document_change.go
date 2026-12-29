package domain

import "time"

type DocumentChangeRequest struct {
	ProfileID                   string         `json:"profileId"`
	ApplicationID               string         `json:"applicationId"`
	DocumentID                  string         `json:"documentId"`
	Kind                        DocumentKind   `json:"kind"`
	ExpectedApplicationRevision time.Time      `json:"expectedApplicationRevision"`
	ExpectedDocumentRevision    time.Time      `json:"expectedDocumentRevision"`
	ExpectedLatestVersionID     *string        `json:"expectedLatestVersionId"`
	IdempotencyKey              string         `json:"idempotencyKey"`
	Change                      DocumentChange `json:"change"`
}

// Field order matches the parsed edit and restore schemas in document-command.ts.
// The receipt hashes JSON.stringify([scope, command]) in this order.
type DocumentChange struct {
	UnitID    string  `json:"unitId,omitempty"`
	Text      *string `json:"text,omitempty"`
	Expected  *string `json:"expected,omitempty"`
	Operation string  `json:"operation"`
	VersionID string  `json:"versionId,omitempty"`
	Index     *int    `json:"index,omitempty"`
	Direction string  `json:"direction,omitempty"`
	JobID     string  `json:"jobId,omitempty"`
}

func (c DocumentChange) DraftPart() bool {
	switch c.Operation {
	case "leaveOut", "putBack", "move", "addParagraph":
		return true
	}
	return false
}

// Receipt binds the authenticated identity separately from all client input.
// Use the same timestamps sent over the internal bridge, including omitted
// trailing fractional zeros, so retries survive switching writers.
func (r DocumentChangeRequest) Receipt(token string) (string, string, error) {
	key, err := mobileJSONHash([]string{"document-change-v1", token, r.IdempotencyKey})
	if err != nil {
		return "", "", err
	}
	scope := struct {
		ID                  string       `json:"id"`
		TokenID             string       `json:"tokenId"`
		ProfileID           string       `json:"profileId"`
		DocumentID          string       `json:"documentId"`
		Document            DocumentKind `json:"document"`
		DocumentRevision    time.Time    `json:"documentRevision"`
		ApplicationRevision time.Time    `json:"applicationRevision"`
		LatestVersionID     *string      `json:"latestVersionId"`
	}{r.ApplicationID, token, r.ProfileID, r.DocumentID, r.Kind, r.ExpectedDocumentRevision, r.ExpectedApplicationRevision, r.ExpectedLatestVersionID}
	hash, err := mobileJSONHash([]any{scope, r.Change})
	return key, "document-change:" + hash, err
}
