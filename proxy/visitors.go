// How many connections visitors may hold open, so a flood of them can't take the server's memory.

package main

import (
	"log/slog"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/bigint/meridian/proto"
)

const (
	// maxVisitors is every open connection on ports 80 and 443 together. A connection costs up to
	// some 100 KB, most of it a WebSocket's buffers, so these fit the proxy's memory limit.
	maxVisitors = 10_000
	// maxVisitorsEach is one address's. A browser holds one connection over HTTP/2 and closes it
	// after 75 idle seconds, so an office or a mobile network behind one address fits many times
	// over, while filling maxVisitors takes ten addresses.
	maxVisitorsEach = 1_000
	// refusedEvery is how often refusals are logged at most.
	refusedEvery = time.Minute
)

// Visitors counts the public listeners' open connections, by address.
type Visitors struct {
	max, each int

	mu       sync.Mutex
	open     int
	from     map[netip.Addr]int
	refused  int
	reported time.Time
}

func newVisitors(max, each int) *Visitors {
	return &Visitors{max: max, each: each, from: map[netip.Addr]int{}}
}

// Enter counts conn until it closes; false when there is no room for it. Cloudflare's addresses
// each stand for many visitors, so only the total limits them.
func (v *Visitors) Enter(peer netip.Addr, conn *net.TCPConn) (net.Conn, bool) {
	shared := proto.FromCloudflare(peer)
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.open >= v.max || (!shared && v.from[peer] >= v.each) {
		v.refuse()
		return nil, false
	}
	v.open++
	if !shared {
		v.from[peer]++
	}
	return &visitorConn{TCPConn: conn, leave: func() { v.leave(peer, shared) }}, true
}

func (v *Visitors) leave(peer netip.Addr, shared bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.open--
	if shared {
		return
	}
	if v.from[peer]--; v.from[peer] == 0 {
		delete(v.from, peer)
	}
}

func (v *Visitors) refuse() {
	v.refused++
	if time.Since(v.reported) < refusedEvery {
		return
	}
	slog.Warn("too many open connections: closed some unanswered", "closed", v.refused, "open", v.open, "addresses", len(v.from))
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
