package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestReminderTimer(t *testing.T) {
	var log bytes.Buffer
	started := make(chan struct{})
	calls := 0
	stop := startReminders(t.Context(), func(ctx context.Context, now time.Time) (int, error) {
		calls++
		if calls == 1 {
			return 0, errors.New("private fixture")
		}
		close(started)
		<-ctx.Done()
		return 0, ctx.Err()
	}, slog.New(slog.NewTextHandler(&log, nil)), time.Millisecond, time.Millisecond)
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		stop()
		t.Fatal("no second check")
	}
	stop()
	if calls != 2 || !strings.Contains(log.String(), "check failed") || strings.Contains(log.String(), "private fixture") {
		t.Fatal("timer did not retry, redact and stop")
	}
}
