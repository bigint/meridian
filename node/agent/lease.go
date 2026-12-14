package agent

// Meridian extends a lease with relative seconds, so the two hosts' clocks never meet.

import "time"

const maxLease = 120 * time.Second

type lease struct {
	// Zero when never watched.
	Until time.Time
}

func (l *lease) Watch(seconds uint32) {
	until := time.Now().Add(min(time.Duration(seconds)*time.Second, maxLease))
	if until.After(l.Until) {
		l.Until = until
	}
}

func (l *lease) Live() bool {
	return time.Now().Before(l.Until)
}
