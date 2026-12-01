package live

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/bigint/meridian/server/internal/store/db"
)

// RequestService is the service a kamal-proxy request line was logged under:
// its lines are one JSON object with msg "Request" (kamal-proxy v0.10.3).
func RequestService(message string) (string, bool) {
	if !strings.HasPrefix(message, "{") || !strings.Contains(message, `"Request"`) {
		return "", false
	}
	// kamal-proxy repeats keys for logged headers; the decoder keeps the last.
	var object struct {
		Msg     string `json:"msg"`
		Service string `json:"service"`
	}
	if json.Unmarshal([]byte(message), &object) != nil || object.Msg != "Request" {
		return "", false
	}
	return object.Service, true
}

// Services are the names kamal-proxy logs an app's requests under: Kamal
// deploys each role as "<service>-<role>[-<destination>]".
func Services(app db.App) []string {
	var out []string
	for _, r := range app.Roles {
		parts := []string{app.Service, r.Name}
		if app.Destination != "" {
			parts = append(parts, app.Destination)
		}
		out = append(out, strings.Join(parts, "-"))
	}
	return out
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

// relayTraffic hands a kamal-proxy batch to the readers of each app being
// read (their own requests) and of the fleet (every request), with the
// batch's notices. Traffic is live only: a backlog's lines stop here.
func (h *Hub) relayTraffic(ctx context.Context, serverID, proxyID int64, b Batch) {
	h.mu.Lock()
	served := h.now().Before(h.trafficServer[serverID])
	h.mu.Unlock()
	if !served {
		return
	}
	q := db.New(h.Store.ReadDB())
	ids, err := q.ListAppIDsOnServer(ctx, serverID)
	if err != nil {
		return
	}
	owners := map[string]int64{}
	var watched []int64
	for _, id := range ids {
		if !id.Valid || !h.trafficLive(appKey(id.Int64)) {
			continue
		}
		app, err := q.GetApp(ctx, id.Int64)
		if err != nil {
			continue
		}
		watched = append(watched, app.ID)
		for _, s := range Services(app) {
			owners[s] = app.ID
		}
	}
	fleet := h.trafficLive(Fleet)
	if len(watched) == 0 && !fleet {
		return
	}
	var all []Line
	byApp := map[int64][]Line{}
	if !b.Backlog {
		for _, l := range b.Lines {
			service, ok := RequestService(l.M)
			if !ok {
				continue
			}
			all = append(all, l)
			if owner, ok := owners[service]; ok {
				byApp[owner] = append(byApp[owner], l)
			}
		}
	}
	status := b.Dropped > 0 || b.Ended || b.Off || b.Refused != ""
	deliver := func(subject string, lines []Line) {
		if len(lines) == 0 && !status {
			return
		}
		msg := encode(map[string]any{"type": "traffic", "data": trafficBatch{
			Container: b.Container, Source: proxyID, Lines: lines, Dropped: b.Dropped, Ended: b.Ended, Off: b.Off, Refused: b.Refused,
		}})
		h.mu.Lock()
		h.toReaders(h.traffic[subject], msg)
		h.mu.Unlock()
	}
	for _, id := range watched {
		deliver(appKey(id), byApp[id])
	}
	if fleet {
		deliver(Fleet, all)
	}
}
