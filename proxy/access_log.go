package main

import (
	"encoding/json/jsontext"
	"encoding/json/v2"

	"github.com/bigint/meridian/proto"
)

// AccessLog writes one JSON line per request to stdout, for the node's agent to collect.
type AccessLog struct {
	out *Stdout
}

func newAccessLog(out *Stdout) *AccessLog {
	return &AccessLog{out: out}
}

// Write sends line as one line, so it never interleaves with the proxy's own logs.
func (l *AccessLog) Write(line *proto.AccessLine) {
	// Strings, integers and a string map: it always encodes.
	data, err := json.Marshal(line, jsontext.AllowInvalidUTF8(true))
	if err != nil {
		return
	}
	l.out.Send(append(data, '\n'))
}
