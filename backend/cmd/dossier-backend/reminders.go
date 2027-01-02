package main

import (
	"context"
	"log/slog"
	"time"
)

// The database day marker owns deduplication. The timer never sends anything.
func startReminders(parent context.Context, queue func(context.Context, time.Time) (int, error), log *slog.Logger, first, interval time.Duration) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(first)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			if ctx.Err() != nil {
				return
			}
			pass, stop := context.WithTimeout(ctx, 15*time.Second)
			count, err := queue(pass, time.Now().UTC())
			stop()
			if err != nil && ctx.Err() == nil {
				log.Warn("daily reminder check failed; check saved time zone, subscriptions and queue limits")
			} else if count > 0 {
				log.Info("daily reminders queued", "deliveries", count)
			}
			timer.Reset(interval)
		}
	}()
	return func() { cancel(); <-done }
}
