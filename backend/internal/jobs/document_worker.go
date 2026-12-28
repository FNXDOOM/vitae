package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

// ProcessDocument handles one owned document claim. API cancellation and
// process lifetime remain separate from the provider's limited time budget.
func (w *UnitWorker) ProcessDocument(ctx context.Context, job string) error {
	if w.document == nil {
		return store.ErrConflict
	}
	if ctx == nil {
		return store.ErrValidation
	}
	execution, claimed, err := w.store.ClaimDocument(ctx, job, time.Now().UTC())
	if err != nil || !claimed {
		return w.rejectInvalidRewrite(ctx, job, err)
	}
	var executionErr error
	if execution.Changed {
		executionErr = store.ErrConflict
	} else {
		answer, generateErr := w.document(ctx, execution, func(reservation context.Context, prepared store.DocumentExecution) error {
			execution.SourceFingerprint = prepared.SourceFingerprint
			err := w.store.ReserveDocumentProvider(reservation, prepared, time.Now().UTC())
			if err != nil {
				return fmt.Errorf("document provider reservation: %w", err)
			}
			execution.ProviderStarted = true
			return nil
		})
		if generateErr == nil {
			execution.ProviderStarted = true
			_, executionErr = w.store.CompleteDocument(ctx, execution, answer, time.Now().UTC())
			if executionErr != nil {
				executionErr = fmt.Errorf("document final save: %w", executionErr)
			}
		} else {
			executionErr = generateErr
		}
	}
	if executionErr == nil {
		return nil
	}
	stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, stopErr := w.store.StopGoJob(stopCtx, execution.Scope.JobID, "RUNNING", time.Now().UTC())
	if stopErr != nil {
		return errors.Join(executionErr, stopErr)
	}
	return executionErr
}
