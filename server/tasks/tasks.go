// Package tasks runs the server's background work in named groups of goroutines.
//
// A panic is logged and closes [Tasks.Failed], and the server then stops, so a dead subsystem
// can't look healthy.
package tasks

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"time"
)

// Tasks holds the groups, in the order they were made.
type Tasks struct {
	groups []*Group
	failed context.Context
	fail   context.CancelFunc
}

// Group is goroutines that are asked to stop together.
type Group struct {
	name   string
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	fail   context.CancelFunc
}

// New returns a Tasks with no groups yet.
func New() *Tasks {
	failed, fail := context.WithCancel(context.Background())
	return &Tasks{failed: failed, fail: fail}
}

// Sub returns a separate Tasks whose panics fail t as well.
func (t *Tasks) Sub() *Tasks {
	return &Tasks{failed: t.failed, fail: t.fail}
}

// Failed is closed once any task panicked.
func (t *Tasks) Failed() <-chan struct{} {
	return t.failed.Done()
}

// Group makes a group. Groups made later stop earlier.
func (t *Tasks) Group(name string) *Group {
	ctx, cancel := context.WithCancel(context.Background())
	group := &Group{name: name, ctx: ctx, cancel: cancel, fail: t.fail}
	t.groups = append(t.groups, group)
	return group
}

// Cancel asks the first group of that name to stop.
func (t *Tasks) Cancel(name string) {
	for _, group := range t.groups {
		if group.name == name {
			group.cancel()
			return
		}
	}
}

// Shutdown stops the groups, last made first. They share one deadline, so the whole shutdown fits
// the supervisor's stop timeout.
func (t *Tasks) Shutdown(deadline time.Time) {
	for i := len(t.groups) - 1; i >= 0; i-- {
		group := t.groups[i]
		group.cancel()
		stopped := make(chan struct{})
		go func() {
			group.wg.Wait()
			close(stopped)
		}()
		timer := time.NewTimer(time.Until(deadline))
		select {
		case <-stopped:
		case <-timer.C:
			// Past the deadline, a group that has just stopped still counts as stopped.
			select {
			case <-stopped:
			default:
				slog.Error("background tasks are still running; going on without them", "group", group.name)
			}
		}
		timer.Stop()
	}
}

// Context is cancelled when the group is asked to stop.
func (g *Group) Context() context.Context {
	return g.ctx
}

// Go runs task in a new goroutine of the group.
func (g *Group) Go(task func()) {
	g.wg.Go(func() {
		defer func() {
			recovered := recover()
			if recovered == nil {
				return
			}
			slog.Error("panicked", "panic", fmt.Sprintf("%v\n%s", recovered, debug.Stack()))
			slog.Error("a background task panicked; stopping", "group", g.name)
			g.fail()
		}()
		task()
	})
}
