package scheduler

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/store/storetest"
)

// call is one SyncNow the stub saw.
type call struct {
	project  int64
	force    bool
	deadline time.Time
	release  chan struct{} // closed by the test to let the call return
	ctx      context.Context
}

// stubSyncer blocks every call until the test releases it, and records them.
type stubSyncer struct {
	mu        sync.Mutex
	calls     []*call
	running   map[int64]int
	atOnce    int // most calls running at once
	perProj   int // most calls of one project running at once
	started   chan *call
	autoFree  bool // calls return at once
	failWith  error
	runningNo int
}

func newStub() *stubSyncer {
	return &stubSyncer{running: map[int64]int{}, started: make(chan *call, 100)}
}

func (s *stubSyncer) SyncNow(ctx context.Context, id int64, force bool) error {
	c := &call{project: id, force: force, release: make(chan struct{}), ctx: ctx}
	c.deadline, _ = ctx.Deadline()
	s.mu.Lock()
	s.calls = append(s.calls, c)
	s.running[id]++
	s.runningNo++
	s.atOnce = max(s.atOnce, s.runningNo)
	s.perProj = max(s.perProj, s.running[id])
	auto, fail := s.autoFree, s.failWith
	s.mu.Unlock()
	s.started <- c
	if !auto {
		select {
		case <-c.release:
		case <-ctx.Done():
		}
	}
	s.mu.Lock()
	s.running[id]--
	s.runningNo--
	s.mu.Unlock()
	return fail
}

func (s *stubSyncer) all() []*call {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]*call(nil), s.calls...)
}

// next is the next call to start, or nil if none does within a moment.
func (s *stubSyncer) next(t *testing.T) *call {
	t.Helper()
	select {
	case c := <-s.started:
		return c
	case <-time.After(5 * time.Second):
		t.Fatal("no sync started")
		return nil
	}
}

// quiet fails the test when a sync starts in the next 100 ms.
func (s *stubSyncer) quiet(t *testing.T) {
	t.Helper()
	select {
	case c := <-s.started:
		t.Fatalf("a sync of project %d started (force %v)", c.project, c.force)
	case <-time.After(100 * time.Millisecond):
	}
}

type stubSessions struct {
	mu    sync.Mutex
	calls int
}

func (s *stubSessions) DeleteExpiredSessions(context.Context) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return 0, nil
}

func (s *stubSessions) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// newScheduler is a Scheduler over a migrated store with no projects; its tickers
// are far off, so only the test's calls start syncs. Run is not started.
func newScheduler(t *testing.T) (*Scheduler, *stubSyncer, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	stub := newStub()
	s := New(ctx, storetest.NewMigrated(t), stub, &stubSessions{}, quietLog())
	t.Cleanup(cancel)
	return s, stub, cancel
}

func TestPollIsDroppedWhileASyncRunsOrWaits(t *testing.T) {
	s, stub, _ := newScheduler(t)
	s.Poll(1)
	first := stub.next(t)
	if first.force {
		t.Fatal("a poll's sync was forced")
	}
	s.Poll(1)
	s.Poll(1)
	s.Poll(1)
	stub.quiet(t)

	close(first.release)
	stub.quiet(t)
	if n := len(stub.all()); n != 1 {
		t.Fatalf("%d syncs ran, want 1", n)
	}

	// With one waiting, Poll is dropped too, and only the waiting one runs.
	s.Poll(1)
	second := stub.next(t)
	s.SyncLater(1, false)
	s.Poll(1)
	close(second.release)
	third := stub.next(t)
	close(third.release)
	stub.quiet(t)
	if n := len(stub.all()); n != 3 {
		t.Fatalf("%d syncs ran, want 3", n)
	}
}

func TestSyncLaterWaitsItsTurnAndIsNeverDropped(t *testing.T) {
	s, stub, _ := newScheduler(t)
	s.Poll(1)
	first := stub.next(t)
	s.SyncLater(1, true)
	stub.quiet(t) // it waits for the poll's sync

	close(first.release)
	second := stub.next(t)
	if second.project != 1 || !second.force {
		t.Fatalf("got project %d force %v, want project 1 forced", second.project, second.force)
	}
	close(second.release)
	stub.quiet(t)
}

func TestTwoSyncNowClicksRunOneAfterTheCurrent(t *testing.T) {
	s, stub, _ := newScheduler(t)
	s.Poll(1)
	first := stub.next(t)
	s.SyncLater(1, true)
	s.SyncLater(1, true)
	close(first.release)
	second := stub.next(t)
	if !second.force {
		t.Fatal("the waiting sync wasn't forced")
	}
	close(second.release)
	stub.quiet(t)
	if n := len(stub.all()); n != 2 {
		t.Fatalf("%d syncs ran, want 2", n)
	}
	if stub.perProj != 1 {
		t.Fatalf("%d syncs of project 1 ran at once", stub.perProj)
	}
}

func TestForceSurvivesJoining(t *testing.T) {
	s, stub, _ := newScheduler(t)
	s.Poll(1)
	first := stub.next(t)
	s.SyncLater(1, false)
	s.SyncLater(1, true)
	s.SyncLater(1, false)
	close(first.release)
	second := stub.next(t)
	if !second.force {
		t.Fatal("the waiting sync wasn't forced")
	}
	close(second.release)
	stub.quiet(t)
	if n := len(stub.all()); n != 2 {
		t.Fatalf("%d syncs ran, want 2", n)
	}
}

func TestDifferentProjectsSyncTogether(t *testing.T) {
	s, stub, _ := newScheduler(t)
	s.Poll(1)
	s.Poll(2)
	a, b := stub.next(t), stub.next(t)
	if a.project == b.project {
		t.Fatalf("both syncs were of project %d", a.project)
	}
	close(a.release)
	close(b.release)
}

func TestAtMostFourAtOnce(t *testing.T) {
	s, stub, _ := newScheduler(t)
	for id := int64(1); id <= 6; id++ {
		s.Poll(id)
	}
	var first []*call
	for range 4 {
		first = append(first, stub.next(t))
	}
	stub.quiet(t) // the other two wait for a slot
	// A poll of a project that waits for a slot is still dropped.
	for id := int64(1); id <= 6; id++ {
		s.Poll(id)
	}
	stub.quiet(t)

	close(first[0].release)
	close(first[1].release)
	rest := []*call{stub.next(t), stub.next(t)}
	for _, c := range append(first[2:], rest...) {
		close(c.release)
	}
	stub.quiet(t)
	if stub.atOnce != 4 {
		t.Fatalf("most at once = %d, want 4", stub.atOnce)
	}
	if n := len(stub.all()); n != 6 {
		t.Fatalf("%d syncs ran, want 6", n)
	}
}

func TestASyncIsGivenThirtyMinutes(t *testing.T) {
	s, stub, _ := newScheduler(t)
	s.Poll(1)
	c := stub.next(t)
	defer close(c.release)
	if d := time.Until(c.deadline); d < 30*time.Minute-time.Second || d > 30*time.Minute+time.Second {
		t.Fatalf("deadline is %v away, want 30 minutes", d)
	}
}

func TestAStuckSyncGivesItsProjectBack(t *testing.T) {
	s, stub, _ := newScheduler(t)
	s.Hold = 50 * time.Millisecond
	s.Poll(1)
	stub.next(t) // never released; its context ends
	s.SyncLater(1, false)
	stub.next(t)
}

func TestReconcilePollsEveryProject(t *testing.T) {
	st := storetest.NewMigrated(t)
	for _, name := range []string{"A", "B", "C"} {
		err := st.WriteTx(context.Background(), func(tx *sql.Tx) error {
			now := store.Time{Time: time.Now().UTC()}
			_, err := db.New(tx).CreateProject(context.Background(), db.CreateProjectParams{
				Name: name, GitHost: "github", RepoFullName: "example/" + name, DefaultBranch: "main",
				ConfigGlobs: store.Strings{"deploy/*.yml"}, CreatedAt: now, UpdatedAt: now,
			})
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := newStub()
	stub.autoFree = true
	s := New(ctx, st, stub, &stubSessions{}, quietLog())
	s.ReconcileEvery = 20 * time.Millisecond
	done := make(chan struct{})
	go func() { s.Run(); close(done) }()

	seen := map[int64]int{}
	for len(seen) < 3 || minCount(seen) < 2 {
		c := stub.next(t)
		if c.force {
			t.Fatal("a reconcile forced a sync")
		}
		seen[c.project]++
	}
	cancel()
	<-done
}

func minCount(m map[int64]int) int {
	n := 1 << 30
	for _, v := range m {
		n = min(n, v)
	}
	return n
}

func TestExpiredSessionsAreDeleted(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sessions := &stubSessions{}
	s := New(ctx, storetest.NewMigrated(t), newStub(), sessions, quietLog())
	s.SessionsEvery = 20 * time.Millisecond
	done := make(chan struct{})
	go func() { s.Run(); close(done) }()

	deadline := time.Now().Add(5 * time.Second)
	for sessions.count() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("expired sessions weren't deleted")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestExpiredSessionsAreDeletedAtStart(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sessions := &stubSessions{}
	s := New(ctx, storetest.NewMigrated(t), newStub(), sessions, quietLog()) // its ticker is an hour off
	done := make(chan struct{})
	go func() { s.Run(); close(done) }()

	deadline := time.Now().Add(5 * time.Second)
	for sessions.count() < 1 {
		if time.Now().After(deadline) {
			t.Fatal("expired sessions weren't deleted at start")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
}

// panicSessions panics on every call.
type panicSessions struct{}

func (panicSessions) DeleteExpiredSessions(context.Context) (int64, error) {
	panic("sessions table gone")
}

func TestAPanickingTaskIsLoggedAndRunGoesOn(t *testing.T) {
	log := &logBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	// No store: reconcile panics reading it.
	s := New(ctx, nil, newStub(), panicSessions{}, slog.New(slog.NewTextHandler(log, nil)))
	s.ReconcileEvery = 10 * time.Millisecond
	s.SessionsEvery = 10 * time.Millisecond
	done := make(chan struct{})
	go func() { s.Run(); close(done) }()

	// Each task panics again at its next tick: Run went on.
	deadline := time.Now().Add(5 * time.Second)
	for strings.Count(log.String(), `task=reconcile`) < 2 || strings.Count(log.String(), `panic="sessions table gone"`) < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("log %q lacks two panics of each task", log.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(log.String(), `msg="scheduler task panicked" task="delete expired sessions"`) {
		t.Fatalf("log %q doesn't name the session sweep", log.String())
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run didn't return within a second")
	}
}

// logBuffer is a log the sync goroutines write while the test reads.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// waitFor waits until the log holds want.
func (b *logBuffer) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(b.String(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("log %q lacks %q", b.String(), want)
		}
		time.Sleep(time.Millisecond)
	}
}

func TestASyncErrorIsLoggedAndNothingMore(t *testing.T) {
	log := &logBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := newStub()
	stub.autoFree = true
	stub.failWith = errors.New("boom")
	s := New(ctx, storetest.NewMigrated(t), stub, &stubSessions{}, slog.New(slog.NewTextHandler(log, nil)))
	s.Poll(1)
	stub.next(t)
	log.waitFor(t, "boom")
	// The project is given back just after the log line: poll until a sync
	// starts again.
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.Poll(1)
		select {
		case <-stub.started:
			return
		case <-time.After(time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatal("the project wasn't given back after an error")
		}
	}
}

// panicSyncer panics on its first call.
type panicSyncer struct {
	mu    sync.Mutex
	calls int
	ran   chan struct{}
}

func (p *panicSyncer) SyncNow(context.Context, int64, bool) error {
	p.mu.Lock()
	p.calls++
	first := p.calls == 1
	p.mu.Unlock()
	if first {
		panic("bad repository")
	}
	p.ran <- struct{}{}
	return nil
}

func TestAPanickingSyncIsLoggedAndTheProjectSyncsAgain(t *testing.T) {
	log := &logBuffer{}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	syncer := &panicSyncer{ran: make(chan struct{}, 1)}
	s := New(ctx, storetest.NewMigrated(t), syncer, &stubSessions{}, slog.New(slog.NewTextHandler(log, nil)))
	s.MaxConcurrent = 1

	s.Poll(1)
	log.waitFor(t, "bad repository")
	// Its project and its only slot are given back: the next request runs.
	s.SyncLater(1, false)
	select {
	case <-syncer.ran:
	case <-time.After(5 * time.Second):
		t.Fatal("the project didn't sync again after a panic")
	}
}

func TestRunReturnsWhenItsContextEnds(t *testing.T) {
	s, stub, cancel := newScheduler(t)
	done := make(chan struct{})
	go func() { s.Run(); close(done) }()
	s.Poll(1)
	c := stub.next(t)
	s.SyncLater(1, true) // waits; must not start after the cancel

	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run didn't return within a second")
	}
	if c.ctx.Err() == nil {
		t.Fatal("the sync's context didn't end")
	}
	s.SyncLater(2, false)
	s.Poll(3)
	stub.quiet(t)
}
