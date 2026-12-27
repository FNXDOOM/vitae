package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

// RefinementUnits reads only the scoped document, just as the mobile source
// contract does. Sender/signature remain in the private frame, never prompts.
func (s *Store) RefinementUnits(ctx context.Context, execution DocumentExecution) ([]domain.DocumentUnit, []domain.DocumentUnit, error) {
	document, err := s.GetDocument(ctx, execution.Scope.ApplicationID, execution.Scope.ProfileID, execution.Scope.Kind)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: scoped refinement document", ErrConflict)
	}
	public := []domain.DocumentUnit{}
	for _, unit := range document.Units {
		if unit.ID == "sender" || unit.ID == "signature" {
			continue
		}
		public = append(public, unit)
	}
	if execution.Scope.Kind == domain.DocumentKindResume {
		return public, nil, nil
	}
	if execution.Scope.Kind == domain.DocumentKindCoverLetter {
		return nil, public, nil
	}
	return nil, nil, ErrValidation
}

func DocumentUnitsJSON(units []domain.DocumentUnit) (json.RawMessage, error) {
	encoded, err := json.Marshal(units)
	return encoded, err
}
