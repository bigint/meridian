package main

import (
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"

	"github.com/bigint/meridian/proto"
)

var errClientGone = errors.New("the client went away")

// send goes on to the next address only while none of the request was taken: its connect failed, or
// another node said it doesn't serve the host, before the body was read. It is the response, or
// errClientGone when the client left first, or the error that failed it.
func (p *Proxy) send(r *http.Request, outgoing *http.Request, route *Route, host string, pending *Pending) (*http.Response, error) {
	target, local, rest, body := route.Target, route.LocalAt(route.Target), route.Rest, outgoing.Body
	for {
		// A copy: net/http may still hold the last one after its connect failed.
		attempt := outgoing.WithContext(outgoing.Context())
		var lent *Lent
		if body != nil {
			lent = newLent(body)
			attempt.Body = lent
		}
		response, err := p.Transport.RoundTrip(attempt)
		if err != nil && r.Context().Err() != nil {
			return nil, errClientGone
		}
		if err != nil {
			slog.Warn("proxy error", "service", route.ServiceName(), "target", target, "error", err)
		}
		if !p.missed(host, target, local, response, err) {
			return response, err
		}
		next, ok := p.next(r, route, host, &rest)
		if !ok {
			return response, err
		}
		if lent != nil {
			if body, ok = lent.Take(); !ok {
				next.Lease.Release()
				return response, err
			}
		}
		if response != nil {
			response.Body.Close()
		}
		target, local = next.Addr, nil
		service := proto.RemoteService
		if next.Lease != nil {
			local = next.Lease.Target
			service = route.ServiceName()
		}
		pending.Retarget(target, service, next.Lease)
		outgoing = outgoing.WithContext(outgoing.Context())
		outgoing.URL = next.URL
	}
}

// missed is whether the request didn't get to a copy of the service, so another address may take
// it. It notes that, or that the address answers again.
func (p *Proxy) missed(host, target string, local *Target, response *http.Response, err error) bool {
	unreachable := isConnectError(err)
	switch {
	case local != nil && unreachable:
		local.Unreachable()
	case local != nil:
		local.Reached()
	case unreachable:
		p.Remote.Unreachable(target)
	default:
		p.Remote.Reached(target)
		if err == nil && response.Header.Get(xMeridianUnserved) != "" {
			p.Remote.Unserved(host, target)
			return true
		}
	}
	return unreachable
}

// nextTarget is the address a request goes on to; Lease is nil for another node's.
type nextTarget struct {
	Addr  string
	URL   *url.URL
	Lease *Lease
}

// next takes the next usable address off rest; false when none is left.
func (p *Proxy) next(r *http.Request, route *Route, host string, rest *[]string) (nextTarget, bool) {
	for len(*rest) > 0 {
		next := nextTarget{Addr: (*rest)[0]}
		*rest = (*rest)[1:]
		if route.LocalAt(next.Addr) != nil {
			// Its lease was let go, so the service may have moved, or gone, meanwhile.
			_, lease, ok := p.Table.Acquire(host)
			if !ok {
				continue
			}
			next.Lease = lease
			next.Addr = lease.Target.Addr
		}
		target, err := upstreamURL(requestPathAndQuery(r), next.Addr)
		if err != nil {
			next.Lease.Release()
			slog.Warn("invalid target", "target", next.Addr, "error", err)
			continue
		}
		next.URL = target
		return next, true
	}
	return nextTarget{}, false
}

// isConnectError is whether err is a failed connect, before any of the request went out.
func isConnectError(err error) bool {
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && opErr.Op == "dial"
}
