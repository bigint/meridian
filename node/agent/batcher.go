package agent

import (
	"math"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const (
	batchEvery  = 250 * time.Millisecond
	maxLogLines = 500
	maxLogBytes = 256 << 10
)

type logBatcher struct {
	Container string
	Backlog   bool
	Lines     []proto.LogLine
	Size      int
	Dropped   int64
	// Zero when none.
	Opened time.Time
	Sent   time.Time
}

func newBatcher(container string) *logBatcher {
	return &logBatcher{Container: container}
}

func (b *logBatcher) Add(line docker.Line, history bool) (proto.LogBatch, bool) {
	now := time.Now()
	var done proto.LogBatch
	var ok bool
	if len(b.Lines) > 0 && b.Backlog != history {
		done, ok = b.Flush(false)
	}
	if len(b.Lines) == 0 {
		b.Backlog = history
	}
	if len(b.Lines) >= maxLogLines || b.Size+len(line.Message) > maxLogBytes {
		done, ok = b.Flush(false)
	}
	if b.Opened.IsZero() {
		b.Opened = now
	}
	b.Size += len(line.Message)
	b.Lines = append(b.Lines, line.LogLine())
	return done, ok
}

func (b *logBatcher) FlushDue() (proto.LogBatch, bool) {
	if len(b.Lines) == 0 && b.Dropped == 0 {
		return proto.LogBatch{}, false
	}
	now := time.Now()
	old := !b.Opened.IsZero() && now.Sub(b.Opened) >= batchEvery
	if old || (b.full() && b.sinceSent(now) >= batchEvery) {
		return b.Flush(false)
	}
	return proto.LogBatch{}, false
}

func (b *logBatcher) full() bool {
	return len(b.Lines) >= maxLogLines || b.Size+proto.MaxMessageBytes+len(proto.Ellipsis) > maxLogBytes
}

// Held is full and may not go out yet: the caller waits before adding another line.
func (b *logBatcher) Held() bool {
	return b.full() && b.sinceSent(time.Now()) < batchEvery
}

func (b *logBatcher) Wait() time.Duration {
	return max(batchEvery-b.sinceSent(time.Now()), 0)
}

func (b *logBatcher) sinceSent(now time.Time) time.Duration {
	if b.Sent.IsZero() {
		return math.MaxInt64
	}
	return now.Sub(b.Sent)
}

func (b *logBatcher) Skip() {
	b.Dropped++
	if b.Opened.IsZero() {
		b.Opened = time.Now()
	}
}

// Flush: an empty batch goes only if it carries drops or the end.
func (b *logBatcher) Flush(ended bool) (proto.LogBatch, bool) {
	if !ended && len(b.Lines) == 0 && b.Dropped == 0 {
		return proto.LogBatch{}, false
	}
	batch := proto.LogBatch{
		Container: b.Container,
		Backlog:   b.Backlog,
		Lines:     b.Lines,
		Dropped:   b.Dropped,
		Ended:     ended,
	}
	b.Lines = nil
	b.Dropped = 0
	b.Size = 0
	b.Opened = time.Time{}
	b.Sent = time.Now()
	return batch, true
}
