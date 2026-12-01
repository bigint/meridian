// Package scheduler runs the work Solid Queue and config/recurring.yml ran for
// the Rails app: every 30 seconds it looks at every project, syncing the ones
// nothing is syncing; every hour it deletes expired sessions. It does this in
// the server's own process, with a ticker and a little state per project.
package scheduler

import (
	"context"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// Syncer is what runs one project's sync: *gitsync.Syncer.
type Syncer interface {
	SyncNow(ctx context.Context, projectID int64, force bool) error
}

// Sessions deletes the sessions that have expired: *auth.Service.
type Sessions interface {
	DeleteExpiredSessions(ctx context.Context) (int64, error)
}

// Scheduler decides when each project syncs. A sync reads GitHub outside its
// write transaction and assumes no other sync of the same project runs, so
// the Scheduler runs at most one per project, however many ask.
type Scheduler struct {
	ReconcileEvery time.Duration // 30 s
	SessionsEvery  time.Duration // 1 h
	Hold           time.Duration // 30 min: the longest one sync may hold its project
	MaxConcurrent  int           // 4: syncs running at once, across projects

	ctx      context.Context
	store    *store.Store
	syncer   Syncer
	sessions Sessions
	log      *slog.Logger

	mu       sync.Mutex
	closed   bool // Run has seen ctx end: nothing new starts
	projects map[int64]*project
	slots    chan struct{}
	syncs    sync.WaitGroup
}

// project is what the Scheduler knows of one project while a sync of it is
// running or waiting for a slot. A project nothing syncs has no entry.
type project struct {
	waiting bool // a sync someone asked for waits its turn
	force   bool // and it is forced
}

// New returns a Scheduler with the intervals above, whose syncs end when ctx
// does.
func New(ctx context.Context, st *store.Store, sync Syncer, sessions Sessions, log *slog.Logger) *Scheduler {
	return &Scheduler{
		ReconcileEvery: 30 * time.Second,
		SessionsEvery:  time.Hour,
		Hold:           30 * time.Minute,
		MaxConcurrent:  4,
		ctx:            ctx,
		store:          st,
		syncer:         sync,
		sessions:       sessions,
		log:            log,
		projects:       map[int64]*project{},
	}
}

// Run reconciles and deletes expired sessions at once, then on its tickers,
// until ctx ends. It returns when every sync has stopped.
func (s *Scheduler) Run() {
	reconcile := time.NewTicker(s.ReconcileEvery)
	defer reconcile.Stop()
	sessions := time.NewTicker(s.SessionsEvery)
	defer sessions.Stop()

	s.safely("reconcile", s.reconcile)
	s.safely("delete expired sessions", s.deleteExpiredSessions)
	for {
		select {
		case <-s.ctx.Done():
			s.mu.Lock()
			s.closed = true
			s.mu.Unlock()
			s.syncs.Wait()
			return
		case <-reconcile.C:
			s.safely("reconcile", s.reconcile)
		case <-sessions.C:
			s.safely("delete expired sessions", s.deleteExpiredSessions)
		}
	}
}

// safely runs one of Run's tasks. A panic in it is logged, and Run goes on:
// the server keeps serving, and the task runs again at its next tick.
func (s *Scheduler) safely(task string, run func()) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("scheduler task panicked", "task", task, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	run()
}

func (s *Scheduler) reconcile() {
	projects, err := db.New(s.store.ReadDB()).ListProjects(s.ctx)
	if err != nil {
		if s.ctx.Err() == nil {
			s.log.Error("list projects", "error", err)
		}
		return
	}
	for _, p := range projects {
		s.Poll(p.ID)
	}
}

func (s *Scheduler) deleteExpiredSessions() {
	n, err := s.sessions.DeleteExpiredSessions(s.ctx)
	if err != nil {
		if s.ctx.Err() == nil {
			s.log.Error("delete expired sessions", "error", err)
		}
		return
	}
	if n > 0 {
		s.log.Info("deleted expired sessions", "count", n)
	}
}

// Poll is the 30-second look at a project: it starts a sync, not forced,
// unless one of the project is running or waiting, and then it does nothing.
func (s *Scheduler) Poll(projectID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ctx.Err() != nil {
		return
	}
	if _, busy := s.projects[projectID]; busy {
		return
	}
	s.startLocked(projectID, false)
}

// SyncLater is a sync someone asked for. It starts at once when nothing of the
// project runs; otherwise it waits for the running one, and is never dropped.
// Requests that arrive while one waits join it, and it is forced when any of
// them was.
func (s *Scheduler) SyncLater(projectID int64, force bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.ctx.Err() != nil {
		return
	}
	p, busy := s.projects[projectID]
	if !busy {
		s.startLocked(projectID, force)
		return
	}
	p.waiting = true
	p.force = p.force || force
}

// startLocked starts the goroutine that syncs the project, then any sync that
// waited, and forgets the project. The caller holds s.mu.
func (s *Scheduler) startLocked(projectID int64, force bool) {
	if s.slots == nil {
		s.slots = make(chan struct{}, max(s.MaxConcurrent, 1))
	}
	s.projects[projectID] = &project{}
	s.syncs.Add(1)
	go s.syncProject(projectID, force)
}

func (s *Scheduler) syncProject(projectID int64, force bool) {
	defer s.syncs.Done()
	for {
		s.syncOnce(projectID, force)

		s.mu.Lock()
		p := s.projects[projectID]
		if !p.waiting || s.ctx.Err() != nil {
			delete(s.projects, projectID)
			s.mu.Unlock()
			return
		}
		force = p.force
		p.waiting, p.force = false, false
		s.mu.Unlock()
	}
}

// syncOnce waits for a slot, then runs one sync for at most Hold.
func (s *Scheduler) syncOnce(projectID int64, force bool) {
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-s.ctx.Done():
		return
	}
	// select may pick the slot when the context has ended too.
	if s.ctx.Err() != nil {
		return
	}
	// A panic in a sync is logged and the project is given back: the server
	// goes on, and the project syncs again on the next request.
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("sync panicked", "project", projectID, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	ctx, cancel := context.WithTimeout(s.ctx, s.Hold)
	defer cancel()
	if err := s.syncer.SyncNow(ctx, projectID, force); err != nil && s.ctx.Err() == nil {
		s.log.Error("sync", "project", projectID, "error", err)
	}
}
