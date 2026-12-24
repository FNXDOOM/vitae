package api

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type documentChangeRequest struct {
	ProfileID                   string              `json:"profileId"`
	ApplicationID               string              `json:"applicationId"`
	DocumentID                  string              `json:"documentId"`
	Kind                        domain.DocumentKind `json:"kind"`
	ExpectedApplicationRevision time.Time           `json:"expectedApplicationRevision"`
	ExpectedDocumentRevision    time.Time           `json:"expectedDocumentRevision"`
	ExpectedLatestVersionID     *string             `json:"expectedLatestVersionId"`
	IdempotencyKey              string              `json:"idempotencyKey"`
	Change                      documentChange      `json:"change"`
}

type documentChange struct {
	Operation string  `json:"operation"`
	UnitID    string  `json:"unitId,omitempty"`
	Expected  *string `json:"expected,omitempty"`
	Text      *string `json:"text,omitempty"`
	VersionID string  `json:"versionId,omitempty"`
}

// The boolean indicates a replay. Only a complete acknowledgement means success.
func (s *Server) callDocumentChange(ctx context.Context, authorization string, request documentChangeRequest) (bool, error) {
	reply, err := s.postMobileInternal(ctx, authorization, auth.MobileDocumentPath, request)
	if err != nil {
		return false, err
	}
	var compact bytes.Buffer
	if reply.status != 200 || json.Compact(&compact, reply.body) != nil || compact.String() != `{"applied":true}` {
		return false, errRegenerationUnavailable
	}
	return reply.replayed, nil
}
