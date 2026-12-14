package main

import (
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"

	"github.com/bigint/meridian/proto"
)

// errClientGone is a request whose client left before its response.
var errClientGone = errors.New("the client went away")

// send falls back only when the connect failed, so no body left yet. It is the response, or
// errClientGone when the client left first, or the error that failed it.
func (p *Proxy) send(r *http.Request, outgoing *http.Request, route *Route, host string, pending *Pending) (*http.Response, error) {
	// sent notes on this node's own copy whether the request reached it.
	sent := func(target string, local *Target, err error) {
		if local != nil {
			if isConnectError(err) {
				local.Unreachable()
			} else {
				local.Reached()
			}
		}
		if err != nil {
			slog.Warn("proxy error", "service", route.ServiceName(), "target", target, "error", err)
		}
	}
	var again *http.Request
	if route.Fallback != "" {
		again = outgoing.Clone(outgoing.Context())
	}
	var lent *Lent
	if outgoing.Body != nil {
		lent = newLent(outgoing.Body)
		outgoing.Body = lent
	}
	response, err := p.Transport.RoundTrip(outgoing)
	if err != nil && r.Context().Err() != nil {
		return nil, errClientGone
	}
	sent(route.Target, route.LocalAt(route.Target), err)
	if err == nil {
		return response, nil
	}
	if route.Fallback == "" || !isConnectError(err) {
		return nil, err
	}
	var body io.ReadCloser
	if lent != nil {
		taken, ok := lent.Take()
		if !ok {
			return nil, err
		}
		body = taken
	}
	fallback := route.Fallback
	var lease *Lease
	if route.LocalAt(fallback) != nil {
		_, acquired, ok := p.Table.Acquire(host)
		if !ok {
			return nil, err
		}
		lease = acquired
		fallback = lease.Target.Addr
	}
	target, err := upstreamURL(requestPathAndQuery(r), fallback)
	if err != nil {
		lease.Release()
		slog.Warn("invalid target", "target", fallback, "error", err)
		return nil, err
	}
	again.URL = target
	again.Body = body
	var local *Target
	service := proto.RemoteService
	if lease != nil {
		local = lease.Target
		service = route.ServiceName()
	}
	pending.Retarget(fallback, service, lease)
	response, err = p.Transport.RoundTrip(again)
	if err != nil && r.Context().Err() != nil {
		return nil, errClientGone
	}
	sent(fallback, local, err)
	if err != nil {
		return nil, err
	}
	return response, nil
}

// isConnectError is whether err is a failed connect, before any of the request went out.
func isConnectError(err error) bool {
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && opErr.Op == "dial"
}
