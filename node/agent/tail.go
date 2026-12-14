package agent

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const (
	// Reopen a stream that ended after this pause.
	reopenAfter = 1 * time.Second
	// As far as one slow write can back Docker's stream up.
	linesAhead     = 64
	backlogTimeout = 15 * time.Second
)

const (
	refusedNotFound = "container not found"
	refusedNotOurs  = "not a Meridian container"
	refusedDocker   = "cannot read the container's logs"
)

type tailContext struct {
	Docker *docker.Engine
	Outbox *outbox
	ID     string
	Stop   context.Context
}

func (cx tailContext) Send(batch proto.LogBatch) {
	cx.Outbox.Send(proto.AgentFrame{Logs: &proto.LogsFrame{Batch: &batch}})
}

// Sleep waits, unless the tail is stopped first.
func (cx tailContext) Sleep(wait time.Duration) bool {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-cx.Stop.Done():
		return false
	case <-timer.C:
		return true
	}
}

func refuse(outbox *outbox, container, why string) {
	reply := proto.LogReply{Container: container, Refused: why}
	outbox.Send(proto.AgentFrame{Logs: &proto.LogsFrame{Reply: &reply}})
}

// errTailStopped is a tail stopped while it read.
var errTailStopped = errors.New("the tail stopped")

// unopenedError is a log stream that never opened.
type unopenedError struct {
	err error
}

func (e *unopenedError) Error() string {
	return e.err.Error()
}

func (e *unopenedError) Unwrap() error {
	return e.err
}

// followTail follows the container's logs until stopped; admitted is called once the container is
// let in.
func followTail(cx tailContext, backlog uint32, admitted func()) {
	inspected, why := admit(cx)
	if cx.Stop.Err() != nil {
		return
	}
	if why != "" {
		refuse(cx.Outbox, cx.ID, why)
		return
	}
	admitted()
	if inspected.State != docker.StateRunning && backlog == 0 {
		// Nothing to replay and nothing new to come; a later lease follows it once it runs again.
		return
	}

	// Docker stamps lines with this host's clock.
	since := time.Now().UTC()
	slog.Debug("following container logs", "container", docker.Short(cx.ID), "backlog", backlog)
	from := docker.LogsFromTail(backlog)
	batcher := newBatcher(cx.ID)
	after := since
	reopened := false
	for {
		last, err := pump(cx, from, since, backlog > 0, batcher)
		var unopened *unopenedError
		switch {
		case errors.Is(err, errTailStopped):
			return
		case errors.As(err, &unopened):
			if !reopened {
				why := refusedNotFound
				if !docker.IsNotFound(unopened.err) {
					slog.Warn("container logs: cannot open the stream",
						"container", docker.Short(cx.ID),
						"error", unopened.err.Error())
					why = refusedDocker
				}
				refuse(cx.Outbox, cx.ID, why)
				return
			}
			slog.Warn("container logs: cannot reopen the stream",
				"container", docker.Short(cx.ID),
				"error", unopened.err.Error())
			finishTail(cx, batcher)
			return
		case err != nil:
			slog.Warn("container logs: the stream broke",
				"container", docker.Short(cx.ID),
				"error", err.Error())
		}
		if last != nil && last.After(after) {
			after = *last
		}
		if !stillRunning(cx) {
			finishTail(cx, batcher)
			return
		}
		// A pause, so a stream that keeps closing can't spin.
		if !cx.Sleep(reopenAfter) {
			return
		}
		from = docker.LogsFromAfter(after)
		reopened = true
	}
}

func finishTail(cx tailContext, batcher *logBatcher) {
	if batch, ok := batcher.Flush(true); ok {
		cx.Send(batch)
	}
}

// admit is the container, or why it is refused. Meridian's say-so never replaces this check:
// never the agent's own container.
func admit(cx tailContext) (*docker.Details, string) {
	inspected, err := cx.Docker.Inspect(cx.Stop, cx.ID)
	if err != nil {
		if cx.Stop.Err() != nil {
			return nil, ""
		}
		slog.Warn("container logs: cannot inspect the container",
			"container", docker.Short(cx.ID),
			"error", err.Error())
		return nil, refusedDocker
	}
	// None, or an id that is really a name or a prefix.
	if inspected == nil || inspected.ID != cx.ID {
		return nil, refusedNotFound
	}
	if _, ok := classify(inspected.Labels); !ok {
		return nil, refusedNotOurs
	}
	return inspected, ""
}

func stillRunning(cx tailContext) bool {
	inspected, err := cx.Docker.Inspect(cx.Stop, cx.ID)
	if cx.Stop.Err() != nil || err != nil || inspected == nil {
		return false
	}
	return inspected.ID == cx.ID && inspected.State == docker.StateRunning
}

// pump reads in one goroutine and batches in this one, so a slow write to Meridian never stops the
// reader. It gives the newest line's stamp, and how the stream ended: errTailStopped, an
// *unopenedError, how it broke, or nil.
func pump(cx tailContext, from docker.LogsFrom, since time.Time, hasBacklog bool, batcher *logBatcher) (*time.Time, error) {
	// Every early return below is the tail being stopped, which stops the reader too.
	reading, stopReading := context.WithCancel(cx.Stop)
	defer stopReading()
	reader := cx.Docker.Logs(reading, cx.ID, true, from)
	lines := make(chan docker.Line, linesAhead)
	ended := make(chan error, 1)
	go func() {
		defer close(lines)
		for {
			line, err := reader.Next()
			if reading.Err() != nil {
				ended <- nil
				return
			}
			if errors.Is(err, io.EOF) {
				ended <- nil
				return
			}
			if err != nil {
				if !reader.Opened() {
					err = &unopenedError{err: err}
				}
				ended <- err
				return
			}
			select {
			case lines <- line:
			case <-reading.Done():
				ended <- nil
				return
			}
		}
	}()

	var last *time.Time
	ticker := time.NewTicker(batchEvery / 5)
	defer ticker.Stop()
	for open := true; open; {
		select {
		case <-cx.Stop.Done():
			return nil, errTailStopped
		case line, ok := <-lines:
			if !ok {
				open = false
				break
			}
			if line.At != nil && (last == nil || line.At.After(*last)) {
				at := *line.At
				last = &at
			}
			history := hasBacklog && line.At != nil && !line.At.After(since)
			if batcher.Held() {
				// Drop a live line: waiting would leave the reader further behind Docker.
				if !history {
					batcher.Skip()
					continue
				}
				if !waitTurn(cx, batcher) {
					return nil, errTailStopped
				}
				if batch, ok := batcher.FlushDue(); ok {
					cx.Send(batch)
				}
			}
			if batch, ok := batcher.Add(line, history); ok {
				cx.Send(batch)
			}
		case <-ticker.C:
			if batch, ok := batcher.FlushDue(); ok {
				cx.Send(batch)
			}
		}
	}
	err := <-ended
	if cx.Stop.Err() != nil {
		return nil, errTailStopped
	}
	var unopened *unopenedError
	if errors.As(err, &unopened) {
		return nil, err
	}
	return last, err
}

func waitTurn(cx tailContext, batcher *logBatcher) bool {
	for batcher.Held() {
		if !cx.Sleep(batcher.Wait()) {
			return false
		}
	}
	return true
}

// fetchBacklog reads the last n lines once the follow has let the container in; following is
// closed when the follow has ended.
func fetchBacklog(cx tailContext, n uint32, admitted, following <-chan struct{}, fetching *atomic.Bool) {
	defer fetching.Store(false)
	select {
	case <-cx.Stop.Done():
		return
	case <-admitted:
	case <-following:
		select {
		case <-admitted:
		default:
			return
		}
	}
	bounded, cancel := context.WithTimeout(cx.Stop, backlogTimeout)
	defer cancel()
	cx.Stop = bounded
	readBacklog(cx, n)
}

func readBacklog(cx tailContext, n uint32) {
	reading, stopReading := context.WithCancel(cx.Stop)
	defer stopReading()
	reader := cx.Docker.Logs(reading, cx.ID, false, docker.LogsFromTail(n))
	batcher := newBatcher(cx.ID)
	for {
		line, err := reader.Next()
		if cx.Stop.Err() != nil {
			return
		}
		if err != nil {
			if !errors.Is(err, io.EOF) && !reader.Opened() {
				slog.Warn("container logs: cannot fetch the backlog",
					"container", docker.Short(cx.ID),
					"error", err.Error())
				return
			}
			break
		}
		if !waitTurn(cx, batcher) {
			return
		}
		if batch, ok := batcher.Add(line, true); ok {
			cx.Send(batch)
		}
	}
	if batch, ok := batcher.Flush(false); ok {
		cx.Send(batch)
	}
}
