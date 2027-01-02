package jobs

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

// StartNotificationDelivery acquires ownership during startup. No reservation
// can begin until all configured workers have passed initialization.
func StartNotificationDelivery(parent context.Context, db *store.Store, master string, targets map[string]bool, send store.SendNotification, logger *slog.Logger, ready <-chan struct{}) (func(context.Context) error, error) {
	if parent == nil || db == nil || master == "" || len(targets) == 0 || send == nil || logger == nil || ready == nil {
		return nil, store.ErrValidation
	}
	owner, release, err := db.AcquireWorkerLease(parent, "notification")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(owner)
	done := make(chan struct{})
	allowed := maps.Clone(targets)
	go func() {
		defer close(done)
		defer release()
		select {
		case <-ctx.Done():
			return
		case <-ready:
		}
		timer := time.NewTimer(0)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				if parent.Err() == nil && owner.Err() != nil {
					logger.Error("notification worker lost its lease; restart after checking ownership")
				}
				return
			case <-timer.C:
			}
			handled, err := db.DeliverNotification(ctx, master, allowed, send, time.Now().UTC())
			switch {
			case err != nil:
				if ctx.Err() == nil && !errors.Is(err, store.ErrConflict) {
					logger.Warn("notification queue unavailable; retrying in one minute")
				}
				timer.Reset(time.Minute)
			case handled:
				timer.Reset(250 * time.Millisecond)
			default:
				timer.Reset(5 * time.Second)
			}
		}
	}()
	return func(shutdown context.Context) error {
		cancel()
		select {
		case <-done:
			return nil
		case <-shutdown.Done():
			return shutdown.Err()
		}
	}, nil
}
