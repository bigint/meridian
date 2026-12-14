package hub

// The agent's frames, as pages read them.

import (
	"encoding/json/v2"
	"log/slog"

	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// Batch is a batch of one container's log lines, with what its tail says.
type Batch struct {
	// The container's full id; not sent to the page, which knows it by its placement
	Container string          `json:"-"`
	Lines     []proto.LogLine `json:"lines,omitempty"`
	// The lines are from before the page asked: what the agent kept; not sent to the page
	Backlog bool `json:"-"`
	// Lines the agent dropped since the last batch
	Dropped int64 `json:"dropped,omitzero"`
	// The container stopped
	Ended bool `json:"ended,omitzero"`
	// Why the agent won't tail it
	Refused *string `json:"refused,omitzero"`
}

// Sourced is one container's batch and its placement.
type Sourced struct {
	Batch Batch `json:",embed"`
	// The placement's id
	Source uuid.UUID `json:"source"`
}

// hasStatus is whether the batch says something besides its lines.
func (b *Batch) hasStatus() bool {
	return b.Dropped > 0 || b.Ended || b.Refused != nil
}

func parseLogs(frame proto.LogsFrame) (Batch, bool) {
	var batch Batch
	switch {
	case frame.Batch != nil:
		sent := frame.Batch
		batch = Batch{
			Lines:     sent.Lines,
			Container: sent.Container,
			Backlog:   sent.Backlog,
			Dropped:   sent.Dropped,
			Ended:     sent.Ended,
		}
	case frame.Reply != nil:
		refused := frame.Reply.Refused
		batch = Batch{Container: frame.Reply.Container, Refused: &refused}
	default:
		return Batch{}, false
	}
	if len(batch.Lines) == 0 && !batch.hasStatus() {
		return Batch{}, false
	}
	return batch, true
}

// pageFrame is a message to a page: what it is, and its data.
type pageFrame struct {
	Data any    `json:"data"`
	Type string `json:"type"`
}

func pageMessage(kind string, data any) string {
	return encode(pageFrame{Data: data, Type: kind})
}

// confirmMessage tells a page its line is open.
const confirmMessage = `{"type":"confirm"}`

func encode(value any) string {
	text, err := json.Marshal(value)
	if err != nil {
		// Only structs, strings and numbers here, which always encode.
		slog.Error("live: encode a message", "error", err.Error())
		return "{}"
	}
	return string(text)
}
