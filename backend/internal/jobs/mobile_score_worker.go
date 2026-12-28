package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

// ProcessMobileScore finalizes at most once through the selective Go registry
// and existing score slot. It never retries an unconfirmed model outcome.
func (w *UnitWorker) ProcessMobileScore(ctx context.Context, jobID string) error {
	if w.score == nil {
		return store.ErrConflict
	}
	execution, claimed, err := w.store.ClaimMobileScore(ctx, jobID, time.Now().UTC())
	if err != nil {
		if errors.Is(err, store.ErrConflict) || errors.Is(err, store.ErrUnauthorized) ||
			errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrLegacyExecution) {
			err = errors.Join(err, w.store.RejectQueuedScore(ctx, jobID, time.Now().UTC()))
		}
		return fmt.Errorf("claim score: %w", err)
	}
	if !claimed {
		return nil
	}
	answer, outcomeErr := w.score(ctx, execution, func(ctx context.Context) error {
		if err := w.store.ReserveMobileScore(ctx, &execution); err != nil {
			return fmt.Errorf("reserve score: %w", err)
		}
		execution.ProviderStarted = true
		return nil
	})
	if outcomeErr != nil {
		outcomeErr = fmt.Errorf("generate score: %w", outcomeErr)
	}
	if outcomeErr == nil {
		if !execution.ProviderStarted {
			outcomeErr = fmt.Errorf("%w: provider boundary missing", store.ErrValidation)
		} else if err := w.store.CompleteMobileScore(ctx, execution, answer, time.Now().UTC()); err != nil {
			outcomeErr = fmt.Errorf("complete score: %w", err)
		}
	}
	if outcomeErr == nil {
		return nil
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, stopErr := w.store.StopMobileScore(stopCtx, jobID, time.Now().UTC())
	if stopErr != nil {
		return errors.Join(outcomeErr, fmt.Errorf("stop score: %w", stopErr))
	}
	return outcomeErr
}
