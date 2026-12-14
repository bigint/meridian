// One writer goroutine: a full stdout pipe blocks, so lines past stdoutCapacity are dropped and
// counted.

package main

import (
	"bufio"
	"log/slog"
	"os"
	"sync/atomic"
	"time"
)

const (
	stdoutCapacity    = 8192
	stdoutReportEvery = 10 * time.Second
	// flushTimeout bounds how long the last log lines may take to reach stdout at exit.
	flushTimeout = 2 * time.Second
)

// stdoutMessage is a line, or (when Flush is set) a request to flush and say so.
type stdoutMessage struct {
	Line  []byte
	Flush chan struct{}
}

// Stdout: every user feeds the same goroutine, so lines never interleave. As an io.Writer, each
// Write is one line.
type Stdout struct {
	messages chan stdoutMessage
	dropped  atomic.Uint64
}

func newStdout() *Stdout {
	out := &Stdout{messages: make(chan stdoutMessage, stdoutCapacity)}
	go out.writeLines()
	return out
}

// Send never blocks.
func (s *Stdout) Send(line []byte) {
	select {
	case s.messages <- stdoutMessage{Line: line}:
	default:
		s.dropped.Add(1)
	}
}

// Write takes a copy of p as one line; it never fails.
func (s *Stdout) Write(p []byte) (int, error) {
	s.Send(append([]byte(nil), p...))
	return len(p), nil
}

// Flush waits, up to flushTimeout, for every line sent so far to be written.
func (s *Stdout) Flush() {
	wait := time.NewTimer(flushTimeout)
	defer wait.Stop()
	done := make(chan struct{}, 1)
	select {
	case s.messages <- stdoutMessage{Flush: done}:
	case <-wait.C:
		return
	}
	select {
	case <-done:
	case <-wait.C:
	}
}

func (s *Stdout) writeLines() {
	reported := time.Now()
	tick := time.NewTimer(stdoutReportEvery)
	for {
		tick.Reset(stdoutReportEvery)
		select {
		case first := <-s.messages:
			s.writeBatch(first)
		case <-tick.C:
		}
		if time.Since(reported) >= stdoutReportEvery {
			reported = time.Now()
			if lost := s.dropped.Swap(0); lost > 0 {
				slog.Warn("stdout fell behind; lines dropped", "dropped", lost)
			}
		}
	}
}

// writeBatch: a closed stdout must not take the proxy down; capped batches keep drops reported.
func (s *Stdout) writeBatch(first stdoutMessage) {
	out := bufio.NewWriter(os.Stdout)
	s.writeMessage(out, first)
	for range stdoutCapacity {
		select {
		case message := <-s.messages:
			s.writeMessage(out, message)
		default:
			_ = out.Flush()
			return
		}
	}
	_ = out.Flush()
}

func (s *Stdout) writeMessage(out *bufio.Writer, message stdoutMessage) {
	if message.Flush != nil {
		_ = out.Flush()
		message.Flush <- struct{}{}
		return
	}
	_, _ = out.Write(message.Line)
}
