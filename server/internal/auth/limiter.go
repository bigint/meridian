package auth

import (
	"sync"
	"time"
)

// Limiter allows at most a number of events per key in a sliding window.
type Limiter struct {
	limit  int
	window time.Duration
	now    func() time.Time

	mu     sync.Mutex
	events map[string][]time.Time
}

// NewLimiter returns a Limiter allowing limit events per key in window.
func NewLimiter(limit int, window time.Duration, now func() time.Time) *Limiter {
	return &Limiter{limit: limit, window: window, now: now, events: map[string][]time.Time{}}
}

// Allow records an event for key and reports whether it is within the limit.
// Refused events are not recorded.
func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	cutoff := now.Add(-l.window)

	// Drop keys with nothing recent, so the map cannot grow without bound.
	for k, times := range l.events {
		if k != key && (len(times) == 0 || !times[len(times)-1].After(cutoff)) {
			delete(l.events, k)
		}
	}

	recent := l.events[key][:0]
	for _, t := range l.events[key] {
		if t.After(cutoff) {
			recent = append(recent, t)
		}
	}
	if len(recent) >= l.limit {
		l.events[key] = recent
		return false
	}
	l.events[key] = append(recent, now)
	return true
}

func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.events)
}
