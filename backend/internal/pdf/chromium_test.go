package pdf

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestChromiumExecutableValidation(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"", "chrome", t.TempDir()} {
		if _, err := NewChromium(path, 20*time.Second); !errors.Is(err, ErrBrowserUnavailable) {
			t.Fatalf("NewChromium(%q): %v", path, err)
		}
	}
	if _, err := NewChromium(os.Args[0], 0); !errors.Is(err, ErrBrowserUnavailable) {
		t.Fatalf("zero timeout: %v", err)
	}
}

func TestChromiumInputValidation(t *testing.T) {
	t.Parallel()
	renderer := &Chromium{timeout: time.Second, slots: make(chan struct{}, maxRenderers)}
	for _, html := range [][]byte{nil, []byte("<html></html>"), []byte("<!doctype html><html></html>" + strings.Repeat(" ", maxHTMLBytes))} {
		if _, err := renderer.Render(t.Context(), html); err == nil {
			t.Fatal("invalid HTML accepted")
		}
	}
}

func TestChromiumQueueBound(t *testing.T) {
	t.Parallel()
	renderer := &Chromium{timeout: time.Second, slots: make(chan struct{}, maxRenderers)}
	renderer.slots <- struct{}{}
	renderer.slots <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	for range maxWaiters {
		go func() { _ = renderer.acquire(ctx) }()
	}
	for renderer.waiting.Load() != maxWaiters {
		select {
		case <-t.Context().Done():
			t.Fatal("waiters did not arrive")
		default:
		}
	}
	if err := renderer.acquire(t.Context()); !errors.Is(err, ErrQueueFull) {
		t.Fatalf("queue limit: %v", err)
	}
	cancel()
	for renderer.waiting.Load() != 0 {
		select {
		case <-t.Context().Done():
			t.Fatal("waiter count leaked")
		default:
		}
	}
	<-renderer.slots
	<-renderer.slots
}
