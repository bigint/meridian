// Package scheduler runs Meridian's recurring work in the server's own
// process: deleting expired sessions every hour, and whatever tasks the
// server adds with Every, such as polling GitHub for new commits.
package scheduler

import (
	"context"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

// Sessions deletes the sessions that have expired: *auth.Service.
type Sessions interface {
	DeleteExpiredSessions(ctx context.Context) (int64, error)
}

type task struct {
	name  string
	every time.Duration
	run   func(context.Context)
}

// Scheduler runs each task at once, then on its own ticker, until ctx ends.
type Scheduler struct {
	SessionsEvery time.Duration // 1 h

	ctx      context.Context
	sessions Sessions
	log      *slog.Logger
	tasks    []task
}

// New returns a Scheduler whose tasks end when ctx does.
func New(ctx context.Context, sessions Sessions, log *slog.Logger) *Scheduler {
	return &Scheduler{SessionsEvery: time.Hour, ctx: ctx, sessions: sessions, log: log}
}

// Every adds a task. Call it before Run.
func (s *Scheduler) Every(d time.Duration, name string, run func(context.Context)) {
	s.tasks = append(s.tasks, task{name: name, every: d, run: run})
}

// Run runs every task until ctx ends, and returns when all have stopped. A
// task never overlaps itself: a slow run delays its next tick.
func (s *Scheduler) Run() {
	tasks := append([]task{{name: "delete expired sessions", every: s.SessionsEvery, run: s.deleteExpiredSessions}}, s.tasks...)
	var wg sync.WaitGroup
	for _, t := range tasks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tick := time.NewTicker(t.every)
			defer tick.Stop()
			for {
				s.safely(t)
				select {
				case <-s.ctx.Done():
					return
				case <-tick.C:
				}
			}
		}()
	}
	wg.Wait()
}

// safely runs one task. A panic in it is logged, and the task runs again at
// its next tick.
func (s *Scheduler) safely(t task) {
	defer func() {
		if r := recover(); r != nil {
			s.log.Error("scheduler task panicked", "task", t.name, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	t.run(s.ctx)
}

func (s *Scheduler) deleteExpiredSessions(ctx context.Context) {
	n, err := s.sessions.DeleteExpiredSessions(ctx)
	if err != nil {
		if ctx.Err() == nil {
			s.log.Error("delete expired sessions", "error", err)
		}
		return
	}
	if n > 0 {
		s.log.Info("deleted expired sessions", "count", n)
	}
}
