package ingest

// A full queue answers 429, so a burst never blocks requests or grows memory.

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/tasks"
)

const queueSize = 4000

// shardCount: one runner per shard; a token always lands on the same one, so its snapshots
// apply in order.
const shardCount = 4

type job struct {
	snap    snapshot
	tokenID uuid.UUID
}

// Queue holds the snapshots waiting to be applied.
type Queue struct {
	shards []chan job
}

// NewQueue makes an empty queue; Spawn starts its runners.
func NewQueue() *Queue {
	q := &Queue{}
	for range shardCount {
		q.shards = append(q.shards, make(chan job, queueSize/shardCount))
	}
	return q
}

// push is false when the token's shard is full.
func (q *Queue) push(j job) bool {
	// UUIDv7 ends in random bits.
	shard := int(j.tokenID[15]) % len(q.shards)
	select {
	case q.shards[shard] <- j:
		return true
	default:
		return false
	}
}

func run(ctx context.Context, st *store.Store, h *hub.Hub, jobs <-chan job) {
	for {
		var j job
		select {
		case <-ctx.Done():
			return
		case next, ok := <-jobs:
			if !ok {
				return
			}
			j = next
		}
		machineID := j.snap.MachineID
		server, changed, err := apply(ctx, st, j.snap, j.tokenID)
		var rejected *rejected
		switch {
		case err == nil && changed:
			h.Publish([]hub.Topic{hub.TopicServer(server), hub.TopicFleet})
			// Its region label may have changed, and with it which tunnel it runs.
			h.KickCloudflare()
		case err == nil:
		case errors.As(err, &rejected):
			slog.Info("snapshot rejected", "machine_id", machineID, "reason", rejected.Reason)
		default:
			if ctx.Err() == nil {
				slog.Error("snapshot failed", "machine_id", machineID, "error", err.Error())
			}
		}
	}
}

// Handler takes the agents' snapshots onto the queue.
type Handler struct {
	Store *store.Store
	Queue *Queue
}

// Routes is where agents send their snapshots.
func (s *Handler) Routes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "POST " + proto.SnapshotsPath, Handler: s.handleSnapshot},
	}
}

// Spawn starts a runner for each of the queue's shards. Call it once.
func Spawn(queue *Queue, st *store.Store, hub *hub.Hub, t *tasks.Tasks) {
	group := t.Group("ingest")
	for _, jobs := range queue.shards {
		ctx := group.Context()
		group.Go(func() { run(ctx, st, hub, jobs) })
	}
}
