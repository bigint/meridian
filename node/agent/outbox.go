package agent

import (
	"encoding/json/v2"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/proto"
)

// sendTimeout is as long as a write on the wire may take before the line gives up on it.
const sendTimeout = 5 * time.Second

type outbox struct {
	Ready  *atomic.Bool
	Frames chan<- string
}

func newOutbox(ready *atomic.Bool, frames chan<- string) *outbox {
	return &outbox{Ready: ready, Frames: frames}
}

func (o *outbox) Send(frame proto.AgentFrame) {
	if !o.Ready.Load() {
		return
	}
	text, err := json.Marshal(frame.FromNode())
	if err != nil {
		slog.Error("live line: cannot encode a frame", "error", err.Error())
		return
	}
	timer := time.NewTimer(sendTimeout)
	defer timer.Stop()
	select {
	case o.Frames <- string(text):
	case <-timer.C:
	}
}
