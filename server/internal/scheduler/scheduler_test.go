package scheduler

import (
	"context"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

type countingSessions struct{ n atomic.Int64 }

func (c *countingSessions) DeleteExpiredSessions(context.Context) (int64, error) {
	c.n.Add(1)
	return 0, nil
}

func TestRunsTasksAtOnceAndOnTicks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var polls atomic.Int64
	sessions := &countingSessions{}
	s := New(ctx, sessions, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.SessionsEvery = time.Hour
	s.Every(10*time.Millisecond, "poll", func(context.Context) { polls.Add(1) })
	done := make(chan struct{})
	go func() { s.Run(); close(done) }()
	time.Sleep(55 * time.Millisecond)
	cancel()
	<-done
	if sessions.n.Load() != 1 {
		t.Errorf("sessions cleaned %d times, want 1", sessions.n.Load())
	}
	if n := polls.Load(); n < 3 {
		t.Errorf("polled %d times in 55ms at 10ms, want at least 3", n)
	}
}

func TestPanickingTaskKeepsRunning(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int64
	s := New(ctx, &countingSessions{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.Every(5*time.Millisecond, "boom", func(context.Context) { calls.Add(1); panic("boom") })
	done := make(chan struct{})
	go func() { s.Run(); close(done) }()
	time.Sleep(30 * time.Millisecond)
	cancel()
	<-done
	if calls.Load() < 2 {
		t.Errorf("a panicking task ran %d times, want it to keep running", calls.Load())
	}
}
