package jobs

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

// ProcessProfileTranslation uses only a Go-generated clone/translation ID.
// Model and save failures have their own bounded lifecycle stop, independent
// of any initiating request's cancellation.
func (w *UnitWorker) ProcessProfileTranslation(ctx context.Context, id string) error {
	if w.translator == nil || !strings.HasPrefix(id, "profile_") {
		return store.ErrConflict
	}
	execution, claimed, err := w.store.ClaimProfileTranslation(ctx, id)
	if err != nil || !claimed {
		return err
	}
	var outcomeErr error
	answer, err := w.translator(ctx, execution, func(before context.Context) error {
		if err := w.store.ReserveProfileTranslation(before, execution); err != nil {
			return err
		}
		execution.ProviderStarted = true
		return nil
	})
	if err == nil {
		execution.ProviderStarted = true
		outcomeErr = w.store.CompleteProfileTranslation(ctx, execution, answer)
	} else {
		outcomeErr = err
	}
	if outcomeErr == nil {
		return nil
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, stopErr := w.store.StopProfileTranslation(stopCtx, execution.ID, time.Now().UTC())
	if stopErr != nil {
		return errors.Join(outcomeErr, stopErr)
	}
	return outcomeErr
}
