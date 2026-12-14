// A request holds a Lease on its local target until its body is sent, so a deploy can drain it.

package main

import (
	"errors"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"
)

// remoteService is the service logged for a request that went on to another node's proxy.
const remoteService = "remote"

const connectTimeout = 10 * time.Second

// idleTimeout: under Node's 5s and Meridian's 10s keep-alive, so no request goes out on a closing
// connection.
const idleTimeout = 4 * time.Second

// newTransport speaks HTTP/1 to the targets, keeps idle connections a short while, follows no
// redirects and leaves bodies as they are.
func newTransport() *http.Transport {
	dialer := &net.Dialer{
		Timeout:   connectTimeout,
		KeepAlive: 30 * time.Second,
	}
	return &http.Transport{
		Proxy:               nil,
		DialContext:         dialer.DialContext,
		IdleConnTimeout:     idleTimeout,
		MaxIdleConnsPerHost: math.MaxInt,
		DisableCompression:  true,
	}
}

// Proxy serves one listener's requests.
type Proxy struct {
	Table *Table
	// Nil on the peer listener: it serves only this node's own services.
	Remote    *Remote
	Gate      Gate
	Hop       *Hop
	Log       *AccessLog
	Transport *http.Transport
	// Requests being answered, so a shutdown that cuts connections can wait for their lines.
	Handlers sync.WaitGroup
}

func newProxy(table *Table, hop *Hop, transport *http.Transport, log *AccessLog, gate Gate) *Proxy {
	return &Proxy{
		Table:     table,
		Gate:      gate,
		Hop:       hop,
		Log:       log,
		Transport: transport,
	}
}

// Admits is whether this listener serves peer at all: the connector on the tunnel's, other
// nodes' proxies on the peer listener.
func (p *Proxy) Admits(peer netip.Addr) bool {
	return p.Gate.Admits(peer)
}

// ServeHTTP is only for a peer this listener Admits, whose forwarding headers so count.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.Handlers.Add(1)
	defer p.Handlers.Done()
	start := time.Now()
	trace := p.trace(r.Header)
	// Two Host headers would let the backend read another host than the one routed by: net/http
	// refuses such a request before it gets here.
	host := r.Host
	route, ok := p.route(host)
	if !ok {
		notFound(w, trace)
		return
	}
	peer := peerAddr(r.RemoteAddr)
	line := accessLine(r, host, peer, route)
	if visibleASCII(trace) {
		line.Trace = trace
	}
	// Logs 499 if the client leaves before the response.
	pending := &Pending{
		Log:    p.Log,
		Line:   line,
		Start:  start,
		Remote: route.LocalAt(route.Target) == nil,
		Lease:  route.Lease,
		Trace:  trace,
	}
	route.Lease = nil

	upgrade, upgrading := upgradeProtocol(r)
	to := Upstream{
		Target:   route.Target,
		Host:     host,
		ClientIP: line.ClientIP,
		Trace:    trace,
	}
	outgoing, err := outgoingRequest(r, to, peer, upgrade, upgrading)
	if err != nil {
		slog.Warn("invalid target", "target", route.Target, "error", err)
		pending.RespondEmpty(w, http.StatusBadGateway)
		return
	}
	response, err := p.send(r, outgoing, route, host, pending)
	if errors.Is(err, errClientGone) {
		pending.Write(statusClientClosed, 0)
		return
	}
	if err != nil {
		pending.RespondEmpty(w, http.StatusBadGateway)
		return
	}
	if upgrading && response.StatusCode == http.StatusSwitchingProtocols {
		pending.Upgrade(w, response)
		return
	}
	pending.Respond(w, r, response)
}

// trace starts from CF-Ray on the tunnel listener, the peer's trace on the peer listener. It is
// the header value to send on, or "" for none.
func (p *Proxy) trace(headers http.Header) string {
	var soFar Trace
	if _, tunnel := p.Gate.(*Connector); tunnel {
		soFar = traceFromCfRay(firstHeader(headers, cfRay))
	} else {
		soFar = parseTrace(firstHeader(headers, xMeridianTrace))
	}
	return soFar.Then(p.Hop.Get()).Header()
}

// peerAddr is the address of the connection's other end.
func peerAddr(remoteAddr string) netip.Addr {
	addrPort, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return addrPort.Addr()
}
