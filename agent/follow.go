package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	followEvery = 5 * time.Second // how often the followed set is reconciled with Docker
	// A container may log followRate bytes a second, averaged over
	// followWindow of its own line timestamps; lines past that are dropped and
	// counted.
	followRate   = 1 << 20
	followWindow = 10 * time.Second
	// A container never followed is read from its start, but from no further
	// back than this.
	maxLookback = time.Hour
	// Lines a process prints at once can be stamped just before Docker
	// records StartedAt: a container is read from this much earlier.
	startSlack = time.Second
	// After a container's logs could not be opened, or its stream broke
	// quickly maxQuickBreaks times in a row, it is tried again this much later.
	followRetry    = time.Minute
	quickBreak     = 10 * time.Second // a stream that broke sooner broke quickly
	maxQuickBreaks = 3
	// Torii targets of containers that are gone are kept this long, so lines
	// read late (back-pressure, a resume) still find them, and at most this
	// many of them.
	goneTargetTTL = time.Hour
	maxGoneTarget = 4096
)

// follower ships the logs of every Meridian container on this node to the
// logs table, and the requests Torii logs to the http table, while
// collection runs. Every followEvery it reconciles with Docker's container
// list: a running container nobody follows gets a stream, a stopped one is
// followed until Docker ends its stream (and one that stopped between two
// reconciles is read once to its end), and a removed one's saved position is
// forgotten. A stream resumes after the last line Meridian accepted (the
// state), or after the last line it handled itself when it is reopened in the
// same run; a container never followed is read from its start, at most
// maxLookback back. The shipper's blocking add paces every stream.
type follower struct {
	docker *dockerClient
	sh     *shipper
	st     *state
	log    *slog.Logger
	now    func() time.Time
	every  time.Duration

	// Every container's 12-digit id, with its full id and ids, from the
	// latest list plus the containers gone within goneTargetTTL: what
	// Torii's targets name.
	targets atomic.Pointer[map[string]target]

	// Owned by run.
	gone       map[string]goneTarget // by 12-digit id
	listWarned bool                  // a failed list has been logged
}

// target is a container Torii routes to.
type target struct {
	id  string // the full container id; "" for one that does not exist
	ids ids
}

type goneTarget struct {
	target
	at time.Time // when the list stopped showing it
}

// followed is one container a run follows.
type followed struct {
	id    string
	table string // tableLogs, or tableHTTP for Torii
	ids   ids    // tableLogs only: the ids every row carries

	done atomic.Bool // no stream runs

	// Owned by the stream goroutine while it runs; reconcile reads them only
	// once done is set.
	last    time.Time   // the newest line this run handled
	budget  *byteBudget // the container's budget, kept across reopens
	retryAt time.Time   // a failed stream is not reopened before this
	breaks  int         // quick breaks in a row
	warned  bool        // a failure has been logged; logged once until a stream holds
	// The last stream read to Docker's end of the log with the container
	// stopped: nothing more comes until it runs again. Reconcile also
	// clears it, while no stream runs, when it sees the container running.
	drained bool

	// What lets lines that ship nothing move the saved position: the newest
	// line queued for Meridian and the newest line skipped or dropped since.
	mu     sync.Mutex
	queued time.Time
	passed time.Time
}

// verdict is what becomes of one line.
type verdict int

const (
	shipRow  verdict = iota // a row for the table
	skipLine                // not the table's, never shipped: no drop
	dropLine                // the table's, but it cannot ship: a drop
)

// rowFunc turns one line into a row for e's table.
type rowFunc func(ctx context.Context, e *followed, l logLine) (any, verdict)

func newFollower(d *dockerClient, sh *shipper, st *state) *follower {
	return &follower{docker: d, sh: sh, st: st, log: slog.Default(), now: time.Now, every: followEvery}
}

// run reconciles every f.every until ctx ends, then waits for every stream it
// started to stop. Positions are per run: rows queued when a run stops are
// emptied with the shipper's queues, so the next run starts from the state.
func (f *follower) run(ctx context.Context) {
	defer recoverPanic(f.log, "follower")
	var wg sync.WaitGroup
	all := map[string]*followed{}
	f.gone = map[string]goneTarget{}
	t := time.NewTicker(f.every)
	defer t.Stop()
	for {
		guard(f.log, "follow", func() { f.reconcile(ctx, all, &wg) })
		select {
		case <-ctx.Done():
			wg.Wait()
			// Every stream has stopped: a position the accepted batches
			// allow can still move past the lines that shipped nothing.
			for _, e := range all {
				f.commit(e)
			}
			return
		case <-t.C:
		}
	}
}

// reconcile starts a stream for every Meridian container that needs one,
// moves positions past lines that shipped nothing, and forgets the
// containers Docker no longer lists.
func (f *follower) reconcile(ctx context.Context, all map[string]*followed, wg *sync.WaitGroup) {
	lctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	listed, err := f.docker.listContainers(lctx)
	cancel()
	if err != nil {
		if ctx.Err() == nil && !f.listWarned {
			f.log.Warn("collect logs: cannot list containers", "error", err)
			f.listWarned = true
		}
		return
	}
	f.listWarned = false

	now := f.now()
	seen := make(map[string]bool, len(listed))
	for _, c := range listed {
		seen[c.ID] = true
	}
	f.publishTargets(listed, now)

	for _, c := range listed {
		table, cids, ok := followTable(containerName(c.Names), c.Labels)
		if !ok {
			continue
		}
		e := all[c.ID]
		if e == nil {
			e = &followed{id: c.ID, table: table, ids: cids, budget: newByteBudget(followRate, followWindow)}
			e.done.Store(true)
			all[c.ID] = e
		}
		running := c.State == "running"
		f.commit(e)
		if !e.done.Load() {
			continue
		}
		if running {
			e.drained = false
		}
		if now.Before(e.retryAt) {
			continue
		}
		// A stopped container is read to its end once: it may have run and
		// exited between two reconciles. A read that failed or broke is
		// retried (after retryAt). One never started has no lines.
		if !running && (e.drained || c.State == "created" || c.State == "removing") {
			continue
		}
		e.done.Store(false)
		wg.Go(func() { f.follow(ctx, e) })
	}

	for id, e := range all {
		if !seen[id] && e.done.Load() {
			delete(all, id)
		}
	}
	var gone []string
	for _, id := range f.st.containers() {
		if !seen[id] && all[id] == nil {
			gone = append(gone, id)
		}
	}
	if len(gone) > 0 {
		f.st.forget(gone...)
	}
}

// publishTargets makes the map Torii's lines are filed by: every listed
// container, and the ones gone within goneTargetTTL.
func (f *follower) publishTargets(listed []listedContainer, now time.Time) {
	targets := make(map[string]target, len(listed)+len(f.gone))
	for _, c := range listed {
		targets[short(c.ID)] = target{id: c.ID, ids: labelIDs(c.Labels)}
	}
	if prev := f.targets.Load(); prev != nil {
		for k, t := range *prev {
			if _, listed := targets[k]; !listed {
				if _, known := f.gone[k]; !known {
					f.gone[k] = goneTarget{target: t, at: now}
				}
			}
		}
	}
	for k, g := range f.gone {
		if _, back := targets[k]; back || now.Sub(g.at) > goneTargetTTL {
			delete(f.gone, k)
		}
	}
	if len(f.gone) > maxGoneTarget {
		clear(f.gone)
	}
	for k, g := range f.gone {
		targets[k] = g.target
	}
	f.targets.Store(&targets)
}

// followTable is the table a container's lines go to: Torii's to http, a
// Kaji app's (a svc- service with a role) or any container carrying
// meridian.service to logs. Anything else, and an app whose service id
// cannot be read, is not followed.
func followTable(name string, labels map[string]string) (string, ids, bool) {
	if name == proxyContainerName {
		return tableHTTP, ids{}, true
	}
	app := strings.HasPrefix(labels["service"], "svc-") && labels["role"] != ""
	if !app && labels["meridian.service"] == "" {
		return "", ids{}, false
	}
	cids := labelIDs(labels)
	if cids.Service == 0 {
		return "", ids{}, false
	}
	return tableLogs, cids, true
}

// follow streams one container's lines after its position until Docker ends
// the stream or ctx ends. A line over the container's budget is dropped and
// counted, whenever it was written; the shipper's add, which waits while too
// much is pending or a batch retries, paces the rest.
func (f *follower) follow(ctx context.Context, e *followed) {
	defer e.done.Store(true)
	defer recoverPanic(f.log, "follow "+e.table)
	e.drained = false

	ictx, cancel := context.WithTimeout(ctx, dockerTimeout)
	in, err := f.docker.inspectContainer(ictx, e.id)
	cancel()
	if err != nil {
		f.failed(ctx, e, "cannot inspect the container", err)
		return
	}

	after := e.last
	if p, ok := f.st.get(e.id); ok && p.After(after) {
		after = p
	}
	if after.IsZero() {
		after = startPoint(in, f.now())
	}

	body, err := f.docker.logsAfter(ctx, e.id, after)
	if err != nil {
		f.failed(ctx, e, "cannot open the log stream", err)
		return
	}
	defer body.Close()

	var toRow rowFunc = f.logRow
	if e.table == tableHTTP {
		toRow = newRequestShipper(f, e.id).row
	}
	opened := f.now()
	err = readLogs(body, in.Config.Tty, func(l logLine) bool {
		if ctx.Err() != nil {
			return false
		}
		if l.at.IsZero() || !l.at.After(after) {
			return true // shipped before, or nothing to file it under
		}
		if l.at.After(e.last) {
			e.last = l.at
		}
		row, v := toRow(ctx, e, l)
		if v == shipRow && !e.budget.take(l.at, len(l.M)+lineOverhead) {
			v = dropLine
		}
		switch v {
		case dropLine:
			f.sh.dropped(e.table, 1)
			e.pass(l.at)
		case skipLine:
			e.pass(l.at)
		default:
			e.queue(l.at)
			f.sh.add(e.table, row)
		}
		return ctx.Err() == nil
	})
	if ctx.Err() != nil {
		return
	}
	f.ended(e, f.now().Sub(opened), err)
	e.drained = err == nil && f.stopped(ctx, e.id)
}

// stopped reports whether container id is not running, or gone, after its
// stream ended: then the stream had every line there is.
func (f *follower) stopped(ctx context.Context, id string) bool {
	ictx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	in, err := f.docker.inspectContainer(ictx, id)
	if errors.Is(err, errNotFound) {
		return true
	}
	return err == nil && in.State.Status != "running"
}

// startPoint is where a container never followed is read from: a little
// before it started (or the end of its previous run, if later), and no
// earlier than maxLookback ago. The returned time itself is excluded.
func startPoint(in inspectedContainer, now time.Time) time.Time {
	from := now.Add(-maxLookback)
	if started, ok := dockerTime(in.State.StartedAt); ok {
		s := started.Add(-startSlack)
		if fin, ok := dockerTime(in.State.FinishedAt); ok && fin.Before(started) && fin.After(s) {
			s = fin
		}
		if s.After(from) {
			from = s
		}
	}
	return from
}

// dockerTime parses one of inspect's times; Docker's zero time is not one.
func dockerTime(raw string) (time.Time, bool) {
	t, err := time.Parse(time.RFC3339Nano, raw)
	return t, err == nil && t.Year() > 1
}

// ended handles a stream Docker closed. A stream that held, or ended cleanly,
// clears the failures; one that broke quickly maxQuickBreaks times in a row
// waits followRetry. A cut that looks like an idle timeout (the socket proxy
// closes idle streams) is only a debug line; other breaks warn once.
func (f *follower) ended(e *followed, lasted time.Duration, err error) {
	if err == nil || lasted >= quickBreak {
		e.breaks = 0
	}
	if err == nil {
		if lasted >= followRetry {
			e.warned = false
		}
		return
	}
	if lasted < quickBreak {
		e.breaks++
		if e.breaks >= maxQuickBreaks {
			e.retryAt = f.now().Add(followRetry)
			e.breaks = 0
		}
	}
	if errors.Is(err, io.ErrUnexpectedEOF) && lasted >= quickBreak {
		f.log.Debug("collect logs: the stream was cut; it reopens at the next check", "container", short(e.id), "table", e.table, "error", err)
		return
	}
	if !e.warned {
		f.log.Warn("collect logs: the stream broke; it reopens at the next check", "container", short(e.id), "table", e.table, "error", err)
		e.warned = true
	}
}

// failed records a stream that could not start: it is tried again after
// followRetry, and logged once.
func (f *follower) failed(ctx context.Context, e *followed, what string, err error) {
	if ctx.Err() != nil {
		return
	}
	if errors.Is(err, errNotFound) {
		return // removed: the next list drops it
	}
	e.retryAt = f.now().Add(followRetry)
	if !e.warned {
		f.log.Warn("collect logs: "+what, "container", short(e.id), "table", e.table, "error", err, "retry_in", followRetry.String())
		e.warned = true
	}
}

// logRow is one line as a row of the logs table.
func (f *follower) logRow(_ context.Context, e *followed, l logLine) (any, verdict) {
	return logRow{
		TS:        l.at.UTC(),
		Container: e.id,
		ids:       e.ids,
		Stream:    streamName(l.S),
		Message:   fitMessage(l.M),
	}, shipRow
}

// queue notes a row about to be queued, before it is.
func (e *followed) queue(at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if at.After(e.queued) {
		e.queued = at
	}
}

// pass notes a line handled without a row.
func (e *followed) pass(at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if at.After(e.passed) {
		e.passed = at
	}
}

// commit moves e's saved position past the lines that shipped nothing once
// every row queued before them is accepted: the position has reached the
// newest queued row. Then a restart or a resume never reads them again.
func (f *follower) commit(e *followed) {
	e.mu.Lock()
	queued, passed := e.queued, e.passed
	e.mu.Unlock()
	if passed.IsZero() {
		return
	}
	pos, _ := f.st.get(e.id)
	if !passed.After(pos) || (!queued.IsZero() && pos.Before(queued)) {
		return
	}
	f.st.advance(e.id, passed)
	f.st.save()
}

// byteBudget is a token bucket clocked by the line timestamps: rate bytes for
// every second between two lines, at most rate×window banked, so it measures
// what a container wrote (averaging rate over window), not when the agent got
// to read it. A backlog read late is judged the same as the lines were live.
type byteBudget struct {
	rate   float64
	burst  float64
	tokens float64
	at     time.Time // the newest line timestamp seen
}

func newByteBudget(rate int, window time.Duration) *byteBudget {
	burst := float64(rate) * window.Seconds()
	return &byteBudget{rate: float64(rate), burst: burst, tokens: burst}
}

// take spends n bytes for a line stamped at, if the budget has them. Lines
// stamped before the newest seen (stdout and stderr interleave) add nothing.
func (b *byteBudget) take(at time.Time, n int) bool {
	if !b.at.IsZero() {
		if d := at.Sub(b.at).Seconds(); d > 0 {
			b.tokens = min(b.burst, b.tokens+d*b.rate)
		}
	}
	if at.After(b.at) {
		b.at = at
	}
	if b.tokens < float64(n) {
		return false
	}
	b.tokens -= float64(n)
	return true
}
