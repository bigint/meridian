package agent

import (
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

// source is what a container's lines become: request rows for the proxy, else log rows filed
// under IDs.
type source struct {
	HTTP bool
	IDs  proto.IDs
}

func (s source) Table() proto.Table {
	if s.HTTP {
		return proto.TableHTTP
	}
	return proto.TableLogs
}

func sourceOf(labels map[string]string) (source, bool) {
	if _, ok := labels[proto.ProxyLabel]; ok {
		return source{HTTP: true}, true
	}
	ids := labelIDs(labels)
	if ids.Service == uuid.Nil {
		return source{}, false
	}
	return source{IDs: ids}, true
}

type streamState struct {
	Last    *time.Time
	RetryAt *time.Time
	Warned  bool
	Drained bool
}

// marks let lines that ship nothing still move the saved position.
type marks struct {
	Queued *time.Time
	Passed *time.Time
}

// sharedMarks: the stream writes as it reads, the follower reads at each look.
type sharedMarks struct {
	Mu    sync.Mutex
	Marks marks
}

func (m *sharedMarks) Queue(at time.Time) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.Marks.Queued == nil || at.After(*m.Marks.Queued) {
		m.Marks.Queued = &at
	}
}

func (m *sharedMarks) Pass(at time.Time) {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	if m.Marks.Passed == nil || at.After(*m.Marks.Passed) {
		m.Marks.Passed = &at
	}
}

func (m *sharedMarks) Read() marks {
	m.Mu.Lock()
	defer m.Mu.Unlock()
	return m.Marks
}

// followTask is a running stream; State is what it ends with, set before Done closes.
type followTask struct {
	Done  chan struct{}
	State streamState
}

// followStream is idle with Idle, or running as Running.
type followStream struct {
	Idle    streamState
	Running *followTask
}

type followed struct {
	Source source
	Marks  *sharedMarks
	Stream followStream
}

// settle is the idle stream's state; none while it runs.
func settle(stream *followStream) (*streamState, bool) {
	if stream.Running != nil {
		select {
		case <-stream.Running.Done:
		default:
			return nil, false
		}
		stream.Idle = stream.Running.State
		stream.Running = nil
	}
	return &stream.Idle, true
}

// commit moves the position only once every row queued before it is taken, so a restart never
// reads them again.
func commit(positions *positions, id string, marks *sharedMarks) {
	read := marks.Read()
	if read.Passed == nil {
		return
	}
	passed := *read.Passed
	position, known := positions.Get(id)
	if known && !passed.After(position) {
		return
	}
	if read.Queued != nil && (!known || position.Before(*read.Queued)) {
		return
	}
	positions.Advance(id, passed)
}
