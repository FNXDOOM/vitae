package api

import (
	"sync"
	"time"
)

const maximumLimiterEntries = 1024

type rateWindow struct {
	expiresAt time.Time
	count     int
}

type rateLimiter struct {
	mu      sync.Mutex
	windows map[string]rateWindow
	now     func() time.Time
}

func newRateLimiter() *rateLimiter {
	return &rateLimiter{windows: make(map[string]rateWindow), now: time.Now}
}

func (l *rateLimiter) allow(bucket, key string, limit int, window time.Duration) bool {
	now := l.now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.windows) >= 256 {
		l.pruneLocked(now)
	}
	mapKey := bucket + ":" + key
	current, exists := l.windows[mapKey]
	if !exists || !now.Before(current.expiresAt) {
		if !exists && len(l.windows) >= maximumLimiterEntries {
			return false
		}
		current = rateWindow{expiresAt: now.Add(window), count: 0}
	}
	if current.count >= limit {
		l.windows[mapKey] = current
		return false
	}
	current.count++
	l.windows[mapKey] = current
	return true
}

func (l *rateLimiter) pruneLocked(now time.Time) {
	for key, window := range l.windows {
		if !now.Before(window.expiresAt) {
			delete(l.windows, key)
		}
	}
}
