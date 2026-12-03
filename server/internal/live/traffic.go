package live

import (
	"encoding/json"
	"strings"
)

// RequestService is the service a Torii request line was logged under:
// its lines are one JSON object with msg "Request".
func RequestService(message string) (string, bool) {
	if !strings.HasPrefix(message, "{") || !strings.Contains(message, `"Request"`) {
		return "", false
	}
	// Torii repeats keys for logged headers; the decoder keeps the last.
	var object struct {
		Msg     string `json:"msg"`
		Service string `json:"service"`
	}
	if json.Unmarshal([]byte(message), &object) != nil || object.Msg != "Request" {
		return "", false
	}
	return object.Service, true
}

type trafficBatch struct {
	Container string `json:"container"`
	Source    int64  `json:"source"`
	Lines     []Line `json:"lines,omitempty"`
	Dropped   int    `json:"dropped,omitempty"`
	Ended     bool   `json:"ended,omitempty"`
	Off       bool   `json:"off,omitempty"`
	Refused   string `json:"refused,omitempty"`
}

// relayTraffic hands a Torii batch to the Traffic page's readers: every
// request, with the batch's notices. Traffic is live only: a backlog's lines
// stop here.
func (h *Hub) relayTraffic(serverID, proxyID int64, b Batch) {
	h.mu.Lock()
	served := h.now().Before(h.trafficServer[serverID])
	h.mu.Unlock()
	if !served || !h.trafficLive(Fleet) {
		return
	}
	var lines []Line
	if !b.Backlog {
		for _, l := range b.Lines {
			if _, ok := RequestService(l.M); ok {
				lines = append(lines, l)
			}
		}
	}
	status := b.Dropped > 0 || b.Ended || b.Off || b.Refused != ""
	if len(lines) == 0 && !status {
		return
	}
	msg := encode(map[string]any{"type": "traffic", "data": trafficBatch{
		Container: b.Container, Source: proxyID, Lines: lines, Dropped: b.Dropped, Ended: b.Ended, Off: b.Off, Refused: b.Refused,
	}})
	h.mu.Lock()
	h.toReaders(h.traffic[Fleet], msg)
	h.mu.Unlock()
}
