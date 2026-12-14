package hub

// The agent's frames, as pages read them.

import (
	"encoding/json/v2"
	"log/slog"

	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// Host is a host's figures.
type Host struct {
	// Cores the host has
	Cores float64 `json:"cores"`
}

// ContainerStats is one container's figures; rates are bytes a second.
type ContainerStats struct {
	// Cores busy
	CPUCores float64 `json:"cpu_cores"`
	// The container's full id
	ID string `json:"id"`
	// Bytes
	MemoryLimit float64 `json:"memory_limit"`
	// Bytes
	MemoryUsed float64 `json:"memory_used"`
	NetRx      float64 `json:"net_rx"`
	NetTx      float64 `json:"net_tx"`
}

// Stats is a server's host and running containers, as its agent last sampled them.
type Stats struct {
	Containers []ContainerStats `json:"containers"`
	// Left out when the agent cannot read the host
	Host *Host `json:"host,omitzero"`
}

func parseStats(frame proto.StatsFrame) Stats {
	containers := make([]ContainerStats, 0, len(frame.Containers))
	for _, container := range frame.Containers {
		containers = append(containers, ContainerStats{
			CPUCores:    container.CPUCores,
			ID:          container.ID,
			MemoryLimit: float64(container.MemoryLimit),
			MemoryUsed:  float64(container.MemoryUsed),
			NetRx:       container.NetRx,
			NetTx:       container.NetTx,
		})
	}
	stats := Stats{Containers: containers}
	if frame.Host != nil {
		stats.Host = &Host{Cores: float64(frame.Host.Cores)}
	}
	return stats
}

// Line is one log line.
type Line struct {
	// Docker's RFC 3339 timestamp, as Docker wrote it
	T string           `json:"t"`
	S proto.LineStream `json:"s"`
	M string           `json:"m"`
}

// Batch is a batch of one container's log lines, with what its tail says.
type Batch struct {
	// The container's full id; not sent to the page, which knows it by its placement
	Container string `json:"-"`
	Lines     []Line `json:"lines,omitempty"`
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
		lines := make([]Line, 0, len(sent.Lines))
		for _, line := range sent.Lines {
			lines = append(lines, Line{T: line.T, S: line.S, M: line.M})
		}
		batch = Batch{
			Lines:     lines,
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
func confirmMessage() string {
	return encode(struct {
		Type string `json:"type"`
	}{Type: "confirm"})
}

func agentMessage(message proto.ToNode) string {
	return encode(message)
}

func encode(value any) string {
	text, err := json.Marshal(value)
	if err != nil {
		// Only structs, strings and numbers here, which always encode.
		slog.Error("live: encode a message", "error", err.Error())
		return "{}"
	}
	return string(text)
}
