// How many connections visitors may hold open, so a flood of them can't take the server's memory.

package main

import (
	"log/slog"
	"net"
	"sync"
	"time"
)

const (
	// maxVisitors is every open connection on the tunnel's listener: the connector opens one for
	// each request or WebSocket in flight. A connection costs up to some 100 KB, most of it a
	// WebSocket's buffers, so these fit the proxy's memory limit. One visitor's share is
	// Cloudflare's to limit: here they all come from the connector's one address.
	maxVisitors = 10_000
	// refusedEvery is how often refusals are logged at most.
	refusedEvery = time.Minute
)

// Visitors counts the tunnel listener's open connections.
type Visitors struct {
	max int

	mu       sync.Mutex
	open     int
	refused  int
	reported time.Time
}

func newVisitors(max int) *Visitors {
	return &Visitors{max: max}
}

// Enter counts conn until it closes; false when there is no room for it.
func (v *Visitors) Enter(conn *net.TCPConn) (net.Conn, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.open >= v.max {
		v.refuse()
		return nil, false
	}
	v.open++
	return &visitorConn{TCPConn: conn, leave: v.leave}, true
}

func (v *Visitors) leave() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.open--
}

func (v *Visitors) refuse() {
	v.refused++
	if time.Since(v.reported) < refusedEvery {
		return
	}
	slog.Warn("too many open connections: closed some unanswered", "closed", v.refused, "open", v.open)
	v.refused = 0
	v.reported = time.Now()
}

// visitorConn embeds the connection itself, whose half-close and kernel copies net/http looks for.
type visitorConn struct {
	*net.TCPConn
	once  sync.Once
	leave func()
}

func (c *visitorConn) Close() error {
	c.once.Do(c.leave)
	return c.TCPConn.Close()
}
