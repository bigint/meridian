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

	"github.com/bigint/meridian/proxy/geodns"
)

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
	// Nil on the peer listener; elsewhere it answers the edge's health and ACME challenges.
	Side       *Side
	Challenges *http.Client
	// On the public listeners: visitors straight from the internet, over TLS on 443.
	Public bool
	TLS    bool
	// Names a visitor's country when Cloudflare doesn't; nil for none.
	Locator geodns.Locator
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

// ServeHTTP is only for a peer this listener's Gate admits, whose forwarding headers so count.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.Handlers.Add(1)
	defer p.Handlers.Done()
	start := time.Now()
	if p.Public {
		believe(r, peerAddr(r.RemoteAddr), p.TLS)
	}
	if p.Side != nil && p.answerWellKnown(w, r) {
		return
	}
	trace := p.trace(r.Header)
	// Two Host headers would let the backend read another host than the one routed by: net/http
	// refuses such a request before it gets here.
	host := r.Host
	route, ok := p.route(host)
	if !ok {
		// Not logged: never proxied.
		if trace != "" {
			w.Header().Set(xMeridianTrace, trace)
		}
		http.NotFound(w, r)
		return
	}
	if p.Public && !reachedOverHTTPS(r, p.TLS) {
		if route.Lease != nil {
			route.Lease.Release()
		}
		redirectToHTTPS(w, r)
		return
	}
	peer := peerAddr(r.RemoteAddr)
	line := accessLine(r, host, peer, route)
	// By the visitor's address: on the peer listener, the edge before told it.
	if line.Country == "" && p.Locator != nil {
		if client, err := netip.ParseAddr(line.ClientIP); err == nil {
			if code, ok := p.Locator.Country(client); ok {
				line.Country = code
			}
		}
	}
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

// trace starts from CF-Ray on a public listener, the peer's trace on the peer listener. It is
// the header value to send on, or "" for none.
func (p *Proxy) trace(headers http.Header) string {
	var soFar Trace
	if p.Public {
		soFar = traceFromCfRay(firstHeader(headers, cfRay))
	} else {
		soFar = parseTrace(firstHeader(headers, xMeridianTrace))
	}
	return soFar.Then(p.Hop.Get()).Header()
}

func peerAddr(remoteAddr string) netip.Addr {
	addrPort, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return netip.Addr{}
	}
	return addrPort.Addr()
}
