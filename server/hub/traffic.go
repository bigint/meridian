package hub

// Traffic is live only: a backlog's lines stop here.

import (
	"encoding/json/v2"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

func isRequest(message string) bool {
	// Cheap checks first: most lines aren't requests.
	if !strings.HasPrefix(message, "{") || !strings.Contains(message, proto.AccessMsg) {
		return false
	}
	var line proto.AccessLine
	if err := json.Unmarshal([]byte(message), &line); err != nil {
		return false
	}
	return line.Msg == proto.AccessMsg
}

func (h *Hub) relayTraffic(server uuid.UUID, proxy uuid.UUID, batch Batch) {
	now := time.Now()
	h.mu.Lock()
	read := h.registry.leases.trafficRead(server, now)
	h.mu.Unlock()
	if !read {
		return
	}
	if batch.Backlog {
		batch.Lines = nil
	} else {
		var kept []proto.LogLine
		for _, line := range batch.Lines {
			if isRequest(line.M) {
				kept = append(kept, line)
			}
		}
		batch.Lines = kept
	}
	if len(batch.Lines) == 0 && !batch.hasStatus() {
		return
	}
	message := pageMessage("traffic", Sourced{Batch: batch, Source: proxy})
	h.mu.Lock()
	h.registry.traffic.send(struct{}{}, message)
	h.mu.Unlock()
}
