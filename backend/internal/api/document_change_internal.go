package api

import (
	"bytes"
	"context"
	"encoding/json"

	"github.com/FNXDOOM/vitae/backend/internal/auth"
	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

type documentChangeRequest = domain.DocumentChangeRequest
type documentChange = domain.DocumentChange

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
