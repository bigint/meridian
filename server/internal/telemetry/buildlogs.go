package telemetry

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/server/internal/clickhouse"
	"github.com/bigint/meridian/server/internal/store"
)

const (
	buildFlushEvery = 2 * time.Second
	buildQueue      = 20000
	buildBatch      = 5000
)

type buildLine struct {
	deployment int64
	at         time.Time
	text       string
}

// BuildLogs keeps what builders log in ClickHouse. Append never blocks: it
// queues, and Run inserts in batches.
type BuildLogs struct {
	ch      *clickhouse.Client
	resolve *Resolver
	log     *slog.Logger

	mu      sync.Mutex
	queue   []buildLine
	pending []*batch             // only Run's goroutine touches it
	partial map[int64]*buildLine // a chunk's last line, until its newline comes
}

// NewBuildLogs returns build logs stored through ch, reading deployments from
// st.
func NewBuildLogs(st *store.Store, ch *clickhouse.Client) *BuildLogs {
	return &BuildLogs{ch: ch, resolve: NewResolver(st), log: slog.Default(), partial: map[int64]*buildLine{}}
}

// SetLogger sets where Run says what went wrong.
func (b *BuildLogs) SetLogger(log *slog.Logger) { b.log = log }

// Append queues a deployment's chunk of build log, one row a line, stamped
// now. Lines are dropped while history isn't connected, or when the queue is
// full.
func (b *BuildLogs) Append(deploymentID int64, chunk []byte) {
	if len(chunk) == 0 || !b.ch.Connected() {
		return
	}
	now := time.Now()
	b.mu.Lock()
	defer b.mu.Unlock()
	text := string(chunk)
	if p := b.partial[deploymentID]; p != nil {
		text = p.text + text
		now = p.at
		delete(b.partial, deploymentID)
	}
	for len(text) > 0 {
		line, rest, found := strings.Cut(text, "\n")
		if !found {
			b.partial[deploymentID] = &buildLine{deployment: deploymentID, at: now, text: line}
			break
		}
		text = rest
		b.push(buildLine{deployment: deploymentID, at: now, text: line})
		now = time.Now()
	}
}

func (b *BuildLogs) push(l buildLine) {
	l.text = strings.TrimRight(l.text, "\r")
	if strings.TrimSpace(l.text) == "" {
		return
	}
	if len(b.queue) >= buildQueue {
		return
	}
	b.queue = append(b.queue, l)
}

// Run inserts queued lines every two seconds until ctx ends, then once more.
func (b *BuildLogs) Run(ctx context.Context) {
	t := time.NewTicker(buildFlushEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			flushCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			b.flush(flushCtx, true)
			cancel()
			return
		case <-t.C:
			b.flush(ctx, false)
		}
	}
}

// batch is lines on their way to ClickHouse, with the dedup token they keep
// across retries and, once built, the exact rows they send.
type batch struct {
	token string
	lines []buildLine
	body  []byte
}

// flush inserts what is queued. A line left without its newline is sent once
// a flush has seen it twice (or at shutdown). Queued lines are cut into
// batches once; a batch that fails is retried whole, under its own token.
func (b *BuildLogs) flush(ctx context.Context, all bool) {
	b.mu.Lock()
	now := time.Now()
	for id, p := range b.partial {
		if all || now.Sub(p.at) >= buildFlushEvery {
			b.push(*p)
			delete(b.partial, id)
		}
	}
	lines := b.queue
	b.queue = nil
	b.mu.Unlock()

	for len(lines) > 0 {
		n := min(len(lines), buildBatch)
		var id [16]byte
		_, _ = rand.Read(id[:])
		b.pending = append(b.pending, &batch{token: "build:" + hex.EncodeToString(id[:]), lines: lines[:n]})
		lines = lines[n:]
	}
	total := 0
	for _, p := range b.pending {
		total += len(p.lines)
	}
	for total > buildQueue && len(b.pending) > 1 {
		total -= len(b.pending[0].lines)
		b.pending = b.pending[1:]
	}

	for len(b.pending) > 0 {
		if !b.ch.Connected() {
			b.pending = nil // history was turned off: the rows aren't wanted
			return
		}
		if !b.insert(ctx, b.pending[0]) {
			return
		}
		b.pending = b.pending[1:]
	}
}

func (b *BuildLogs) insert(ctx context.Context, p *batch) bool {
	if p.body == nil {
		var out bytes.Buffer
		for _, l := range p.lines {
			project, service, err := b.resolve.Deployment(ctx, l.deployment)
			if err != nil {
				b.log.Warn("build logs: resolve a deployment", "error", err)
				return false
			}
			msg := clip(l.text, maxMessage)
			level, _ := Level(msg, "stdout")
			_ = emit(&out, BuildLogRow{TS: buildLogTime(l.at), ProjectID: project, ServiceID: service,
				DeploymentID: l.deployment, Level: level, Message: msg})
		}
		p.body = out.Bytes()
	}
	if err := b.ch.Insert(ctx, clickhouse.TableBuildLogs, p.token, bytes.NewReader(p.body)); err != nil {
		if refused(err) {
			b.log.Warn("build logs: ClickHouse refused a batch; dropped", "error", err)
			return true
		}
		if ctx.Err() == nil {
			b.log.Warn("build logs: insert", "error", err)
		}
		return false
	}
	return true
}
