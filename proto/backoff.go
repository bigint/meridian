package proto

import (
	"math/rand/v2"
	"time"
)

// Backoff doubles base with each failure, scaled by [0.8, 1.2) so a fleet started together drifts
// apart, and never past limit.
func Backoff(base, limit time.Duration, failures int) time.Duration {
	wait := limit
	if failures >= 0 && failures < 62 && base <= limit>>failures {
		wait = base << failures
	}
	wait = time.Duration(float64(wait) * (0.8 + 0.4*rand.Float64()))
	return min(wait, limit)
}
