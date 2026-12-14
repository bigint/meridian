// The public side: visitors on ports 80 and 443, straight from the internet. Nothing they send
// about themselves is believed, but for what Cloudflare's own addresses send, for a domain whose
// owner keeps Cloudflare's proxy in front.

package main

import (
	"context"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/proto"
)

const (
	challengePrefix  = "/.well-known/acme-challenge/"
	challengeTimeout = 5 * time.Second
	challengeMax     = 4 << 10
)

// Side is what Meridian last said of this server: its id, Meridian's address, and whether it takes
// visitors.
type Side struct {
	server   atomic.Pointer[string]
	meridian atomic.Pointer[string]
}

func newSide(peering proto.Peering) *Side {
	side := &Side{}
	side.Set(peering)
	return side
}

func (s *Side) Set(peering proto.Peering) {
	server, meridian := peering.Server, strings.TrimSuffix(peering.Meridian, "/")
	s.server.Store(&server)
	s.meridian.Store(&meridian)
}

func (s *Side) Server() string   { return *s.server.Load() }
func (s *Side) Meridian() string { return *s.meridian.Load() }

// Anyone is the public listeners' gate.
type Anyone struct{}

func (Anyone) Admits(netip.Addr) bool { return true }

// answerWellKnown answers the paths every listener a visitor reaches answers itself: the edge's
// health, which says which server this is, and Let's Encrypt's challenges, which Meridian holds.
// It is false for any other path.
func (p *Proxy) answerWellKnown(w http.ResponseWriter, r *http.Request) bool {
	path := r.URL.Path
	switch {
	case path == proto.EdgeHealthPath:
		server := p.Side.Server()
		if server == "" {
			http.Error(w, "This server doesn't know its id yet.", http.StatusServiceUnavailable)
			return true
		}
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, server)
		return true
	case strings.HasPrefix(path, challengePrefix) && (r.Method == http.MethodGet || r.Method == http.MethodHead):
		p.answerChallenge(w, r, strings.TrimPrefix(path, challengePrefix))
		return true
	}
	return false
}

// answerChallenge asks Meridian for the challenge's answer.
func (p *Proxy) answerChallenge(w http.ResponseWriter, r *http.Request, token string) {
	meridian := p.Side.Meridian()
	if meridian == "" || !validToken(token) {
		http.NotFound(w, r)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), challengeTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, meridian+"/acme/challenge/"+token, nil)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	response, err := p.Challenges.Do(request)
	if err != nil {
		http.Error(w, "Meridian didn't answer.", http.StatusServiceUnavailable)
		return
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		http.NotFound(w, r)
		return
	}
	answer, err := io.ReadAll(io.LimitReader(response.Body, challengeMax))
	if err != nil {
		http.Error(w, "Meridian didn't answer.", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write(answer)
}

// validToken: ACME tokens are base64url.
func validToken(token string) bool {
	if token == "" || len(token) > 128 {
		return false
	}
	for i := 0; i < len(token); i++ {
		b := token[i]
		if !(b >= 'a' && b <= 'z') && !(b >= 'A' && b <= 'Z') && !(b >= '0' && b <= '9') && b != '-' && b != '_' {
			return false
		}
	}
	return true
}

func newChallengeClient() *http.Client {
	return &http.Client{
		Timeout: challengeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// redirectToHTTPS sends a plain HTTP visitor to the same address over HTTPS, keeping the method.
func redirectToHTTPS(w http.ResponseWriter, r *http.Request) {
	host := hostOnly(r.Host)
	if host == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Location", "https://"+host+requestPathAndQuery(r))
	w.WriteHeader(http.StatusPermanentRedirect)
}

// cloudflareRanges are Cloudflare's addresses (https://www.cloudflare.com/ips/): only a request
// from one of them may say who the visitor is.
var cloudflareRanges = func() []netip.Prefix {
	var prefixes []netip.Prefix
	for _, text := range []string{
		"173.245.48.0/20", "103.21.244.0/22", "103.22.200.0/22", "103.31.4.0/22",
		"141.101.64.0/18", "108.162.192.0/18", "190.93.240.0/20", "188.114.96.0/20",
		"197.234.240.0/22", "198.41.128.0/17", "162.158.0.0/15", "104.16.0.0/13",
		"104.24.0.0/14", "172.64.0.0/13", "131.0.72.0/22",
		"2400:cb00::/32", "2606:4700::/32", "2803:f800::/32", "2405:b500::/32",
		"2405:8100::/32", "2a06:98c0::/29", "2c0f:f248::/32",
	} {
		prefixes = append(prefixes, netip.MustParsePrefix(text))
	}
	return prefixes
}()

func fromCloudflare(peer netip.Addr) bool {
	peer = peer.Unmap()
	for _, prefix := range cloudflareRanges {
		if prefix.Contains(peer) {
			return true
		}
	}
	return false
}

// untrusted are what a visitor might send to pass for another, or for a hop Meridian trusts.
var untrusted = []string{"Forwarded", xForwardedFor, xForwardedHost, xForwardedProto, xRealIP, cfConnectingIP, cfIPCountry, cfRay, xMeridianTrace}

// believe drops from a visitor's request what only a trusted hop may say. From Cloudflare, its
// own headers and the scheme it says it was reached by stand.
func believe(r *http.Request, peer netip.Addr, tls bool) {
	if fromCloudflare(peer) {
		r.Header.Del("Forwarded")
		r.Header.Del(xForwardedHost)
		r.Header.Del(xRealIP)
		r.Header.Del(xMeridianTrace)
		if tls {
			r.Header.Set(xForwardedProto, "https")
		}
		return
	}
	for _, name := range untrusted {
		r.Header.Del(name)
	}
	if tls {
		r.Header.Set(xForwardedProto, "https")
	}
}

// reachedOverHTTPS is whether the visitor came over HTTPS: to this listener, or to Cloudflare in
// front of it.
func reachedOverHTTPS(r *http.Request, tls bool) bool {
	return tls || firstHeader(r.Header, xForwardedProto) == "https"
}
