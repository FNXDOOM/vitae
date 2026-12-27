package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/store"
)

func TestRetentionShutdown(t *testing.T) {
	started := make(chan struct{})
	stopped := make(chan struct{})
	calls := 0
	sweep := func(ctx context.Context, now time.Time) (store.RetentionCounts, error) {
		calls++
		if calls == 1 {
			return store.RetentionCounts{}, errors.New("temporary failure")
		}
		close(started)
		<-ctx.Done()
		close(stopped)
		return store.RetentionCounts{}, ctx.Err()
	}
	stop := startRetention(t.Context(), sweep, "", slog.New(slog.NewTextHandler(io.Discard, nil)), time.Millisecond)
	defer stop()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("next scheduled sweep never started")
	}
	stop()
	select {
	case <-stopped:
	default:
		t.Fatal("shutdown did not join the active pass")
	}
	if calls != 2 {
		t.Fatalf("got %d passes", calls)
	}
}

func TestRetentionDownloads(t *testing.T) {
	root := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	dir := filepath.Join(root, "downloads")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const old = "12345678-abcd-4321-8765-123456789012.zip"
	const edge = "12345678-abcd-4321-8765-123456789013.zip"
	for _, name := range []string{old, edge, "other.zip", "notes.txt"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := now.Add(-2 * time.Hour)
		if name == edge {
			stamp = now.Add(-time.Hour)
		}
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		dir  string
		want int
	}{{"", 0}, {root, 1}, {root, 0}} {
		if n, err := removeExpiredDownloads(t.Context(), test.dir, now); err != nil || n != test.want {
			t.Fatalf("removed %d files, want %d: %v", n, test.want, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, old)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("old download retained")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 3 {
		t.Fatal("removed unrelated or current download")
	}
}
