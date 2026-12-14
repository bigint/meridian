package presence

import (
	"context"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/store"
)

type Started struct {
	At time.Time
	// About when the Meridian before this one went down.
	LastWord *time.Time
}

func StartedNow(ctx context.Context, db store.DB) (Started, error) {
	var lastWord *time.Time
	err := db.QueryRow(ctx,
		"SELECT MAX(GREATEST(node_seen_at, last_seen_at)) FROM servers WHERE deleted_at IS NULL",
	).Scan(&lastWord)
	if err != nil {
		return Started{}, err
	}
	return Started{At: store.Now(), LastWord: lastWord}, nil
}

// AliveFrom: a server already quiet when Meridian went down was gone; the restart doesn't bring
// it back.
func (s Started) AliveFrom(window time.Duration) time.Time {
	if s.LastWord == nil {
		return s.At
	}
	return s.LastWord.Add(-window)
}

// floor: no node reaches a Meridian that is down, so silence then says nothing of the node.
func (s Started) floor(seen time.Time, window time.Duration) time.Time {
	if !seen.Before(s.AliveFrom(window)) {
		if seen.After(s.At) {
			return seen
		}
		return s.At
	}
	return seen
}

func HeardSince(seen *time.Time, started Started, window time.Duration) *time.Time {
	if seen == nil {
		return nil
	}
	floor := started.floor(*seen, window)
	return &floor
}

// deadAfter is how long a whole server must be silent before its services move to another
// node.
const deadAfter = 5 * time.Minute

// Dead says whether neither the server's agent nor its meridian-node has spoken for
// deadAfter, with Meridian up to hear them. A server never heard is not dead: it never ran
// anything.
func Dead(agent *time.Time, node *time.Time, now time.Time, started Started) bool {
	silent := func(seen *time.Time) bool {
		since := HeardSince(seen, started, deadAfter)
		return since == nil || now.Sub(*since) >= deadAfter
	}
	return (agent != nil || node != nil) && silent(agent) && silent(node)
}

func NodeHeard(nodeSeenAt *time.Time, now time.Time, started Started) bool {
	return nodeSeenAt != nil &&
		!StaleAt(HeardSince(nodeSeenAt, started, StaleAfter), now)
}

// StaleAfter is three missed snapshots.
const StaleAfter = 3 * proto.Interval

const reclaimAfter = 10 * time.Minute

func Stale(server servers.Server, now time.Time) bool {
	return StaleAt(server.LastSeenAt, now)
}

func StaleAt(lastSeenAt *time.Time, now time.Time) bool {
	return silentFor(lastSeenAt, StaleAfter, now)
}

func Reclaimable(server servers.Server, now time.Time) bool {
	return silentFor(server.LastSeenAt, reclaimAfter, now)
}

func silentFor(lastSeenAt *time.Time, quiet time.Duration, now time.Time) bool {
	return lastSeenAt != nil && lastSeenAt.Before(now.Add(-quiet))
}
