// When each certificate is next looked at: how long to wait for a domain to reach Meridian, to back
// off after a failure, and when to renew.

package acme

import "time"

const (
	// A new domain is checked often at first, as its owner is likely changing DNS now.
	waitingFresh      = time.Hour
	waitingFreshEvery = time.Minute
	waitingEvery      = 15 * time.Minute
	// Failing this long with no certificate to serve gives up, until a person asks again.
	giveUpAfter = 72 * time.Hour
	// Renewed this long before it expires: Let's Encrypt's certificates last 90 days.
	renewBefore = 30 * 24 * time.Hour
)

// never is the next try of a certificate that gave up.
var never = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// backoff is the wait after the attempts-th failure in a row.
var backoff = [...]time.Duration{5 * time.Minute, 15 * time.Minute, time.Hour, 6 * time.Hour}

// NextTry is when to try again after a failure: the backoff for attempts, or later if the CA said
// so. Never once it gave up.
func NextTry(attempts int, firstFailedAt time.Time, notAfter *time.Time, retryAfter *time.Time, now time.Time) time.Time {
	if GaveUp(firstFailedAt, notAfter, now) {
		return never
	}
	step := backoff[min(max(attempts, 1), len(backoff))-1]
	next := now.Add(step)
	if retryAfter != nil && retryAfter.After(next) {
		next = *retryAfter
	}
	return next
}

// GaveUp is whether a certificate failing since firstFailedAt has stopped being tried. One being
// renewed never has before it expires, at notAfter, and has giveUpAfter from then too.
func GaveUp(firstFailedAt time.Time, notAfter *time.Time, now time.Time) bool {
	since := firstFailedAt
	if notAfter != nil && notAfter.After(since) {
		since = *notAfter
	}
	return now.Sub(since) >= giveUpAfter
}

// Waiting is when to look again at a domain that doesn't reach Meridian yet.
func Waiting(createdAt time.Time, now time.Time) time.Time {
	if now.Sub(createdAt) < waitingFresh {
		return now.Add(waitingFreshEvery)
	}
	return now.Add(waitingEvery)
}

// RenewAt is when an issued certificate is renewed.
func RenewAt(notAfter time.Time) time.Time {
	return notAfter.Add(-renewBefore)
}
