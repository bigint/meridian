package auth

// Failed sign-ins make the address they came from wait, longer each time. Only the address ever
// waits, alone or for one email: were it the email by itself, anyone could keep an owner out.

import (
	"crypto/sha256"
	"net/netip"
	"sync"
	"time"
)

const (
	// Failures before an address waits: for one email, and for any. The second is higher, as people
	// can share an address.
	emailTries   = 5
	addressTries = 20
	firstWait    = 30 * time.Second
	longestWait  = 15 * time.Minute
	// Failures are forgotten this long after the last one.
	forgetAfter = time.Hour
	// Kept at most, so a flood can't fill the memory.
	maxTracked = 10_000
)

type limitKey [sha256.Size]byte

type failures struct {
	count int
	last  time.Time
}

// wait is how long after the last failure the next try may come, once tries have failed.
func (f failures) wait(tries int) time.Duration {
	if f.count < tries {
		return 0
	}
	return min(firstWait<<min(f.count-tries, 10), longestWait)
}

// Limiter counts failed sign-ins in memory: a restart forgets them.
type Limiter struct {
	mu     sync.Mutex
	failed map[limitKey]failures
}

func NewLimiter() *Limiter {
	return &Limiter{failed: map[limitKey]failures{}}
}

func addressKey(from netip.Addr) limitKey {
	// Whoever has one IPv6 address has its whole /64.
	if from.Is6() {
		network, _ := from.Prefix(64)
		from = network.Addr()
	}
	return sha256.Sum256([]byte(from.String()))
}

func emailKey(from netip.Addr, email string) limitKey {
	address := addressKey(from)
	return sha256.Sum256(append(address[:], normalizeEmail(email)...))
}

// Wait is how long the address must wait before it tries this email again; 0 when it may now. An
// address that isn't known, the zero Addr, never waits: everyone could share it.
func (l *Limiter) Wait(from netip.Addr, email string, now time.Time) time.Duration {
	if !from.IsValid() {
		return 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	left := func(key limitKey, tries int) time.Duration {
		f := l.failed[key]
		if now.Sub(f.last) >= forgetAfter {
			return 0
		}
		return f.last.Add(f.wait(tries)).Sub(now)
	}
	return max(0, left(addressKey(from), addressTries), left(emailKey(from, email), emailTries))
}

// Failed counts a wrong email or password.
func (l *Limiter) Failed(from netip.Addr, email string, now time.Time) {
	if !from.IsValid() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, key := range []limitKey{addressKey(from), emailKey(from, email)} {
		f, known := l.failed[key]
		if !known && len(l.failed) >= maxTracked {
			l.makeRoom(now)
		}
		if now.Sub(f.last) >= forgetAfter {
			f.count = 0
		}
		l.failed[key] = failures{count: f.count + 1, last: now}
	}
}

// SignedIn forgets the email's failures. The address's stay, or an account of one's own would
// clear them.
func (l *Limiter) SignedIn(from netip.Addr, email string) {
	if !from.IsValid() {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.failed, emailKey(from, email))
}

// makeRoom drops what is forgotten anyway, else any one.
func (l *Limiter) makeRoom(now time.Time) {
	for key, f := range l.failed {
		if now.Sub(f.last) >= forgetAfter {
			delete(l.failed, key)
		}
	}
	for key := range l.failed {
		if len(l.failed) < maxTracked {
			return
		}
		delete(l.failed, key)
	}
}
