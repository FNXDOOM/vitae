package store

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/FNXDOOM/vitae/backend/internal/domain"
)

func EditableRefinementUnit(id string) bool {
	return validStoredID(id, 200) && !containsNUL(id) && id != "sender" && id != "signature" && id != "date" &&
		!strings.HasPrefix(id, "certification:") && !strings.HasPrefix(id, "publication:") && !strings.HasPrefix(id, "custom-")
}

func refinementTarget(raw []byte, id string) (domain.DocumentUnit, bool) {
	if EditableRefinementUnit(id) {
		for _, unit := range rewriteUnits(raw) {
			if unit.ID == id {
				return unit, true
			}
		}
	}
	return domain.DocumentUnit{}, false
}

// Use only the document captured during claim. A later read could send an
// unapproved version to the provider even if the final save were refused.
func (s *Store) RefinementUnits(ctx context.Context, execution DocumentExecution) ([]domain.DocumentUnit, []domain.DocumentUnit, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	units := rewriteUnits(execution.OriginalUnits)
	if units == nil || execution.Changed || execution.Operation != DocumentRefine {
		return nil, nil, ErrConflict
	}
	public := []domain.DocumentUnit{}
	for _, unit := range units {
		if unit.ID == "sender" || unit.ID == "signature" || execution.TargetUnitID != "" && unit.ID != execution.TargetUnitID {
			continue
		}
		public = append(public, unit)
	}
	if execution.TargetUnitID != "" && (len(public) != 1 || !EditableRefinementUnit(execution.TargetUnitID)) {
		return nil, nil, ErrConflict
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
