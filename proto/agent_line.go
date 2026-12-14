package proto

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
)

const (
	MaxMessageBytes = 8192
	Ellipsis        = "…"
	Backlog         = 200
)

// AgentFrame is one live frame, as the sampler and tails make it: one of Stats and Logs is set. On
// the wire it is a FromNode.
type AgentFrame struct {
	Stats *StatsFrame
	Logs  *LogsFrame
}

type StatsFrame struct {
	Host       *HostStats       `json:"host,omitzero"`
	Containers []ContainerStats `json:"containers"`
}

type HostStats struct {
	Cores uint32 `json:"cores"`
}

// ContainerStats rates are bytes a second.
type ContainerStats struct {
	ID          string  `json:"id"`
	CPUCores    float64 `json:"cpu_cores"`
	MemoryUsed  int64   `json:"memory_used"`
	MemoryLimit int64   `json:"memory_limit"`
	NetRx       float64 `json:"net_rx"`
	NetTx       float64 `json:"net_tx"`
}

// LogsFrame is one of Batch and Reply; on the wire it is that one's fields alone.
type LogsFrame struct {
	Batch *LogBatch
	Reply *LogReply
}

func (f LogsFrame) MarshalJSONTo(enc *jsontext.Encoder) error {
	if f.Batch != nil {
		return json.MarshalEncode(enc, f.Batch)
	}
	return json.MarshalEncode(enc, f.Reply)
}

// UnmarshalJSONFrom takes a reply when "refused" is there, else a batch.
func (f *LogsFrame) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	data, err := dec.ReadValue()
	if err != nil {
		return err
	}
	var probe struct {
		Refused *string `json:"refused"`
	}
	if err := json.Unmarshal(data, &probe, dec.Options()); err != nil {
		return err
	}
	if probe.Refused != nil {
		var reply LogReply
		if err := json.Unmarshal(data, &reply, dec.Options()); err != nil {
			return err
		}
		*f = LogsFrame{Reply: &reply}
		return nil
	}
	var batch LogBatch
	if err := json.Unmarshal(data, &batch, dec.Options()); err != nil {
		return err
	}
	*f = LogsFrame{Batch: &batch}
	return nil
}

type LogBatch struct {
	Container string    `json:"container"`
	Backlog   bool      `json:"backlog"`
	Lines     []LogLine `json:"lines"`
	Dropped   int64     `json:"dropped"`
	Ended     bool      `json:"ended"`
}

type LogReply struct {
	Container string `json:"container"`
	Refused   string `json:"refused"`
}

type LogLine struct {
	T string     `json:"t"`
	S LineStream `json:"s"`
	M string     `json:"m"`
}

type LineStream string

const (
	LineStreamOut LineStream = "out"
	LineStreamErr LineStream = "err"
)

func (s LineStream) String() string {
	return string(s)
}

func (s *LineStream) UnmarshalText(text []byte) error {
	switch word := LineStream(text); word {
	case LineStreamOut, LineStreamErr:
		*s = word
		return nil
	}
	return &UnknownWord{Kind: "line stream", Word: string(text)}
}
