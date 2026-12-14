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
	maxLookback = time.Hour
	// Lines printed at once can be stamped just before Docker records the start.
	startSlack  = time.Second
	followRetry = 60 * time.Second
)

type streamContext struct {
	Docker    *docker.Engine
	Shipper   *shipper
	Positions *positions
	Targets   *atomic.Pointer[requestTargets]
	Stop      context.Context
}

func follow(cx streamContext, id string, source source, marks *sharedMarks, state streamState) streamState {
	state.Drained = false
	after, ok := startAfter(cx, id, source, &state)
	if !ok {
		return state
	}

	reading, stopReading := context.WithCancel(cx.Stop)
	defer stopReading()
	reader := cx.Docker.Logs(reading, id, true, docker.LogsFromAfter(after))
	var rows *requests
	opened := time.Now()
	var broke error
	for {
		line, err := reader.Next()
		if cx.Stop.Err() != nil {
			return state
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if !reader.Opened() {
				streamFailed(&state, id, source, "cannot open the log stream", err)
				return state
			}
			broke = err
			break
		}
		// Shipped before, or nothing to file it under.
		if line.At == nil || !line.At.After(after) {
			continue
		}
		at := *line.At
		if state.Last == nil || at.After(*state.Last) {
			state.Last = &at
		}
		if !shipLine(cx, id, source, marks, &rows, line, at) {
			return state
		}
	}
	// A stream that ran a while clears the last warning.
	if time.Since(opened) >= followRetry {
		state.Warned = false
	}
	if broke != nil {
		streamFailed(&state, id, source, "the log stream broke", broke)
	}
	state.Drained = broke == nil && containerStopped(cx, id)
	return state
}

func startAfter(cx streamContext, id string, source source, state *streamState) (time.Time, bool) {
	inspected, err := cx.Docker.Inspect(cx.Stop, id)
	if cx.Stop.Err() != nil {
		return time.Time{}, false
	}
	if err != nil {
		streamFailed(state, id, source, "cannot inspect the container", err)
		return time.Time{}, false
	}
	if inspected == nil {
		return time.Time{}, false
	}
	var after *time.Time
	if state.Last != nil {
		last := *state.Last
		after = &last
	}
	if position, ok := cx.Positions.Get(id); ok && (after == nil || position.After(*after)) {
		after = &position
	}
	if after == nil {
		return startPoint(inspected), true
	}
	return *after, true
}

func shipLine(cx streamContext, id string, source source, marks *sharedMarks, rows **requests, line docker.Line, at time.Time) bool {
	ts := at.UTC()
	if !source.HTTP {
		stream := proto.LogStreamStdout
		if line.Stream == proto.LineStreamErr {
			stream = proto.LogStreamStderr
		}
		row := proto.LogRow{
			Ts:        ts,
			Container: id,
			IDs:       source.IDs,
			Stream:    stream,
			Message:   line.Message,
		}
		return ship(cx, id, marks, source.Table(), row, verdictShip, at)
	}
	if *rows == nil {
		*rows = newRequests(cx.Docker, cx.Targets)
	}
	row, verdict := (*rows).Row(ts, line.Message)
	return ship(cx, id, marks, source.Table(), row, verdict, at)
}

func ship(cx streamContext, id string, marks *sharedMarks, table proto.Table, row proto.Row, verdict verdict, at time.Time) bool {
	switch verdict {
	case verdictDrop:
		cx.Shipper.Dropped(table, 1)
		marks.Pass(at)
	case verdictSkip:
		marks.Pass(at)
	case verdictShip:
		marks.Queue(at)
		return cx.Shipper.AddEvent(cx.Stop, row, queuedPosition{Container: id, At: at})
	}
	return true
}

func containerStopped(cx streamContext, id string) bool {
	inspected, err := cx.Docker.Inspect(cx.Stop, id)
	if cx.Stop.Err() != nil || err != nil {
		return false
	}
	return inspected == nil || inspected.State != docker.StateRunning
}

func startPoint(inspected *docker.Details) time.Time {
	from := time.Now().UTC().Add(-maxLookback)
	started, ok := inspected.Started()
	if !ok {
		return from
	}
	start := started.Add(-startSlack)
	if finished, ok := inspected.Finished(); ok && finished.Before(started) && finished.After(start) {
		start = finished
	}
	if start.After(from) {
		from = start
	}
	return from
}

func streamFailed(state *streamState, id string, source source, what string, err error) {
	if docker.IsNotFound(err) {
		return
	}
	retryAt := time.Now().Add(followRetry)
	state.RetryAt = &retryAt
	if !state.Warned {
		slog.Warn("collect logs: "+what,
			"container", docker.Short(id),
			"table", source.Table().String(),
			"error", err.Error(),
			"retry_in", followRetry.String())
		state.Warned = true
	}
}
