package main

import (
	"net/http"
	"net/netip"
	"strconv"
	"strings"

	"github.com/bigint/meridian/proto"
)

// Upstream is where a request goes, and what the backend is told of it.
type Upstream struct {
	Target   string
	Host     string
	ClientIP string
	// "" for none.
	Trace string
}

// outgoingRequest is r as sent on to to.Target, with its forwarding headers set.
func outgoingRequest(r *http.Request, to Upstream, peer netip.Addr, upgrade string, upgrading bool) (*http.Request, error) {
	target, err := upstreamURL(requestPathAndQuery(r), to.Target)
	if err != nil {
		return nil, err
	}
	headers := r.Header.Clone()
	if headers == nil {
		headers = http.Header{}
	}
	trailers := listHas(headers, "Te", "trailers")
	removeHopByHop(headers)
	if trailers {
		headers.Set("Te", "trailers")
	}
	if upgrading {
		headers.Set("Connection", "upgrade")
		headers.Set("Upgrade", upgrade)
	}
	// An absolute URI's authority wins over Host, as in routing, so the backend sees the routed
	// host: r.Host is already that one.

	// The peer is the connector or another node's proxy: what it says of the visitor stands.
	priorFor, hasPriorFor := joinedHeader(headers, xForwardedFor)
	forwardedProto := "http"
	if firstHeader(headers, xForwardedProto) == "https" {
		forwardedProto = "https"
	}
	for _, name := range []string{"Forwarded", xForwardedFor, xForwardedHost, xForwardedProto, xRealIP} {
		headers.Del(name)
	}
	peerIP := peer.String()
	forwardedFor := peerIP
	if hasPriorFor {
		forwardedFor = priorFor + ", " + peerIP
	}
	headers.Set(xForwardedFor, forwardedFor)
	headers.Set(xForwardedHost, to.Host)
	headers.Set(xForwardedProto, forwardedProto)
	headers.Set(xRealIP, to.ClientIP)
	headers.Del(xMeridianTrace)
	if to.Trace != "" {
		headers.Set(xMeridianTrace, to.Trace)
	}
	// net/http would add a User-Agent of its own where the visitor sent none.
	if _, ok := headers["User-Agent"]; !ok {
		headers["User-Agent"] = []string{""}
	}

	outgoing := &http.Request{
		Method:        r.Method,
		URL:           target,
		Proto:         "HTTP/1.1",
		ProtoMajor:    1,
		ProtoMinor:    1,
		Header:        headers,
		Host:          to.Host,
		Body:          r.Body,
		ContentLength: r.ContentLength,
	}
	if r.ContentLength == 0 {
		outgoing.Body = nil
	}
	return outgoing.WithContext(r.Context()), nil
}

// accessLine is r's access line, still without its outcome.
func accessLine(r *http.Request, host string, peer netip.Addr, route *Route) proto.AccessLine {
	headers := r.Header
	peerIP := peer.String()
	firstFor, _, _ := strings.Cut(firstHeader(headers, xForwardedFor), ",")
	clientIP := peerIP
	for _, ip := range []string{strings.TrimSpace(firstHeader(headers, cfConnectingIP)), strings.TrimSpace(firstFor)} {
		if ip != "" {
			clientIP = ip
			break
		}
	}
	country := strings.TrimSpace(firstHeader(headers, cfIPCountry))
	if strings.EqualFold(country, "XX") {
		country = ""
	}
	path, query, _ := strings.Cut(requestPathAndQuery(r), "?")
	reqContentLength, err := strconv.ParseInt(firstHeader(headers, "Content-Length"), 10, 64)
	if err != nil || reqContentLength < 0 {
		reqContentLength = 0
	}
	return proto.AccessLine{
		Level:            proto.AccessLevel,
		Msg:              proto.AccessMsg,
		Service:          route.LoggedService(),
		Target:           route.Target,
		Host:             hostOnly(host),
		Path:             path,
		Query:            query,
		Method:           r.Method,
		RemoteAddr:       peerIP,
		ClientIP:         clientIP,
		Country:          country,
		ReqContentLength: reqContentLength,
		UserAgent:        firstHeader(headers, "User-Agent"),
		Proto:            protoVersion(r),
		CfRay:            firstHeader(headers, cfRay),
	}
}
