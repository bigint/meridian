package geodns

import (
	"net/netip"
	"sync"
	"time"
)

// sweepEvery: buckets idle this long are dropped, so passing sources don't fill memory.
const sweepEvery = time.Minute

// Limiter lets each source address make so many queries a second, with that many in a burst.
type Limiter struct {
	perSecond float64
	mu        sync.Mutex
	buckets   map[netip.Addr]*bucket
	swept     time.Time
}

type bucket struct {
	tokens float64
	at     time.Time
}

func NewLimiter(perSecond int) *Limiter {
	return &Limiter{perSecond: float64(perSecond), buckets: map[netip.Addr]*bucket{}}
}

// Allow takes one query from the source's allowance, and is false when there is none left.
func (l *Limiter) Allow(source netip.Addr, now time.Time) bool {
	source = source.Unmap()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.swept) > sweepEvery {
		for addr, b := range l.buckets {
			if now.Sub(b.at) > sweepEvery {
				delete(l.buckets, addr)
			}
		}
		l.swept = now
	}
	b, ok := l.buckets[source]
	if !ok {
		b = &bucket{tokens: l.perSecond, at: now}
		l.buckets[source] = b
	}
	b.tokens = min(l.perSecond, b.tokens+now.Sub(b.at).Seconds()*l.perSecond)
	b.at = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
