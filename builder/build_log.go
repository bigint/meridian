package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

// sendEvery: each post, empty or not, is also how a build learns it was cancelled.
const sendEvery = time.Second

// BuildLog is a build's log on its way to Meridian. It is sent for the last time once Close is
// called.
type BuildLog struct {
	mu sync.Mutex
	// text is what was written and not yet taken: only the end, as that is all Meridian keeps.
	text   []byte
	closed bool
	done   chan struct{}
}

func (l *BuildLog) Line(line string) {
	l.Write([]byte(line + "\n"))
}

// Write adds p to the log. It never fails.
func (l *BuildLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	// After Close nobody reads the log.
	if !l.closed {
		l.text = keepEnd(l.text, p)
	}
	return len(p), nil
}

// Close sends what is left and ends the log.
func (l *BuildLog) Close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return
	}
	l.closed = true
	close(l.done)
}

// take is what was written since the last take.
func (l *BuildLog) take() []byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	text := l.text
	l.text = nil
	return text
}

// startLog starts sending the log of build id; cancel is called when Meridian says the build was
// cancelled. The channel is closed once the log is sent.
func startLog(api *API, id uuid.UUID, cancel context.CancelFunc) (*BuildLog, chan struct{}) {
	log := &BuildLog{done: make(chan struct{})}
	s := &shipper{api: api, id: id, cancel: cancel}
	shipped := make(chan struct{})
	go func() {
		defer close(shipped)
		s.run(log)
	}()
	return log, shipped
}

// shipper posts a build's log to Meridian.
type shipper struct {
	api    *API
	id     uuid.UUID
	cancel context.CancelFunc
	// pending is only the end, as that is all Meridian keeps.
	pending []byte
	failing bool
}

func (s *shipper) run(log *BuildLog) {
	ticks := time.NewTicker(sendEvery)
	defer ticks.Stop()
	for closed := false; !closed; {
		select {
		case <-log.done:
			closed = true
		case <-ticks.C:
			s.keep(log.take())
			if s.flush(false) {
				return
			}
		}
	}
	s.keep(log.take())
	if s.flush(true) || !s.failing {
		return
	}
	slog.Warn(fmt.Sprintf("build %s: log: gave up on its last %d bytes", s.id, len(s.pending)))
}

func (s *shipper) keep(text []byte) {
	s.pending = keepEnd(s.pending, text)
}

// flush sends what is pending, and says whether Meridian stopped the build. Until the last flush,
// a partly written character waits for the rest, so Meridian never gets half of one.
func (s *shipper) flush(last bool) (stopped bool) {
	pending := s.pending
	s.pending = nil
	if !last {
		whole := wholeChars(pending)
		s.pending = append([]byte(nil), pending[whole:]...)
		pending = pending[:whole]
	}
	sent, err := postAll(s.api, s.id, pending)
	if errors.Is(err, errStopped) {
		s.cancel()
		return true
	}
	if err == nil {
		s.failing = false
		return false
	}
	if !s.failing {
		slog.Warn(fmt.Sprintf("build %s: log: %s", s.id, err))
	}
	s.failing = true
	// Ahead of the held-back partial character, which follows it.
	held := s.pending
	s.pending = nil
	s.keep(pending[sent:])
	s.keep(held)
	return false
}

// keepEnd is text added to kept, cut to its last proto.MaxBuildLogBytes.
func keepEnd(kept, text []byte) []byte {
	kept = append(kept, text...)
	if over := len(kept) - proto.MaxBuildLogBytes; over > 0 {
		kept = kept[over:]
	}
	return kept
}

// postAll posts text in pieces Meridian takes: how much was sent, and the error that stopped it,
// errStopped when Meridian stopped the build.
func postAll(api *API, id uuid.UUID, text []byte) (int, error) {
	sent := 0
	for {
		end := min(sent+proto.MaxLogPost, len(text))
		if end < len(text) {
			// Between characters, as long as that still sends something.
			if whole := sent + wholeChars(text[sent:end]); whole > sent {
				end = whole
			}
		}
		if err := api.AppendLog(context.Background(), id, text[sent:end]); err != nil {
			return sent, err
		}
		sent = end
		if sent == len(text) {
			return sent, nil
		}
	}
}

// wholeChars is the length of text up to its last whole UTF-8 character; bytes that aren't UTF-8
// count as whole.
func wholeChars(text []byte) int {
	for back := 1; back <= min(len(text), utf8.UTFMax); back++ {
		at := len(text) - back
		if utf8.RuneStart(text[at]) {
			if utf8.FullRune(text[at:]) {
				return len(text)
			}
			return at
		}
	}
	return len(text)
}
