package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"regexp"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

type retentionSweep func(context.Context, time.Time) (store.RetentionCounts, error)

// Wait one interval before the first destructive pass. One goroutine owns the
// ticker, and shutdown joins it before closing the database.
func startRetention(parent context.Context, sweep retentionSweep, dir string, log *slog.Logger, interval time.Duration) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticks := time.NewTicker(interval)
		defer ticks.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticks.C:
				if ctx.Err() != nil {
					return
				}
				pass, stop := context.WithTimeout(ctx, 30*time.Second)
				now := time.Now().UTC()
				counts, err := sweep(pass, now)
				if err != nil {
					log.Warn("retention database pass failed")
				} else {
					removed, fileErr := removeExpiredDownloads(pass, dir, now)
					log.Info("retention completed", "jobs", counts.Jobs, "receipts", counts.Receipts,
						"sessions", counts.Sessions, "pastes", counts.Pastes, "downloads", removed,
						"deliveries", counts.Deliveries, "download_error", fileErr != nil, "duration_ms", time.Since(now).Milliseconds())
				}
				stop()
			}
		}
	}()
	return func() { cancel(); <-done }
}

// Only the randomUUID names emitted by zip-pdfs.ts, inside a dedicated
// downloads directory. Never follow links or walk nested directories.
var downloadName = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}\.zip$`)

func removeExpiredDownloads(ctx context.Context, dir string, now time.Time) (int, error) {
	if dir == "" {
		return 0, nil
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	info, err := root.Lstat("downloads")
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.IsDir() {
		return 0, errors.New("expected a private downloads directory")
	}
	downloads, err := root.OpenRoot("downloads")
	if err != nil {
		return 0, err
	}
	defer downloads.Close()
	list, err := downloads.Open(".")
	if err != nil {
		return 0, err
	}
	defer list.Close()
	var removed int
	var failure error
	for removed < 500 {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		entries, err := list.ReadDir(64)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return removed, err
		}
		for _, entry := range entries {
			if removed >= 500 {
				break
			}
			if !downloadName.MatchString(entry.Name()) {
				continue
			}
			file, err := downloads.Lstat(entry.Name())
			if err == nil && file.Mode().IsRegular() && file.ModTime().Before(now.Add(-time.Hour)) {
				if err := ctx.Err(); err != nil {
					return removed, err
				}
				err = downloads.Remove(entry.Name())
				if err == nil {
					removed++
				}
			}
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				failure = err
			}
		}
	}
	return removed, failure
}
