package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"
	"time"

	"github.com/bigint/meridian/server/internal/auth"
)

// hsts is the Strict-Transport-Security value Meridian sends over HTTPS.
const hsts = "max-age=63072000; includeSubDomains"

// maxBodyBytes caps what an API request may send.
const maxBodyBytes = 1 << 20

// middleware wraps a handler.
type middleware func(http.Handler) http.Handler

// chain applies the middleware so that the first one listed runs first.
func chain(h http.Handler, mws ...middleware) http.Handler {
	for i := len(mws) - 1; i >= 0; i-- {
		h = mws[i](h)
	}
	return h
}

// isInternal reports whether the request carries the internal token: it is
// the Next.js server calling over loopback.
//
// The token authorizes nothing. It only stands in for the Host and Origin
// checks, which a server-side call can't pass. Who is asking always comes
// from the session cookie, so a call with the token and no cookie is as
// signed out as any other.
func (d Deps) isInternal(r *http.Request) bool {
	got := r.Header.Get(InternalHeader)
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(d.Config.InternalToken)) == 1
}

// statusRecorder remembers the status a handler wrote.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	if s.status == 0 {
		s.status = code
	}
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if s.status == 0 {
		s.status = http.StatusOK
	}
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the real writer, for flushing and
// for the proxy's upgraded connections.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// requestIDHeader names the header that carries a request's ID.
const requestIDHeader = "X-Request-Id"

// requestIDPattern is what a caller-supplied request ID must look like to be
// kept.
var requestIDPattern = regexp.MustCompile(`^[A-Za-z0-9-]{1,255}$`)

// requestID is the caller's own ID when it is well-formed, else a new random
// one.
func requestID(r *http.Request) string {
	if id := r.Header.Get(requestIDHeader); requestIDPattern.MatchString(id) {
		return id
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		panic("api: no randomness: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// logRequests gives the request an ID, returned in X-Request-Id and passed on
// to what answers it, and writes one line per request: ID, method, path,
// status, duration. Never a query string, header, cookie or body. The health
// check writes no line.
func (d Deps) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := requestID(r)
		w.Header().Set(requestIDHeader, id)
		r = r.Clone(r.Context())
		r.Header.Set(requestIDHeader, id)
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if isHealthCheck(r) {
			return
		}
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		d.Log.Info("request", "request_id", id, "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration", time.Since(start))
	})
}

// noSniff tells browsers to trust every response's Content-Type.
func noSniff(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// isHealthCheck reports whether r is the health check: a GET or HEAD of /up,
// which load balancers send with any Host and over plain http. Any other
// method on /up is an ordinary request, bound for the web server.
func isHealthCheck(r *http.Request) bool {
	return r.URL.Path == "/up" && (r.Method == http.MethodGet || r.Method == http.MethodHead)
}

// isAgent reports whether r is for an agent endpoint: a snapshot, the live
// line, a server joining, a node's desired state or report, or a builder's
// build jobs; or for
// GitHub: its webhook, signed with the App's secret, and the manifest flow's
// callback, signed with its state. Agents and nodes authenticate with a token
// and send no session cookie, which is what the host check guards against
// DNS rebinding, so they may reach Meridian under any name, such as an
// internal one over a VPN.
func isAgent(r *http.Request) bool {
	switch {
	case strings.HasPrefix(r.URL.Path, "/agent/builds/"):
		return r.Method == http.MethodPost || r.Method == http.MethodGet
	case r.Method == http.MethodPost:
		return r.URL.Path == "/agent/snapshots" || r.URL.Path == "/agent/reports" || r.URL.Path == "/agent/join" ||
			r.URL.Path == "/github/webhook"
	case r.Method == http.MethodGet:
		return r.URL.Path == "/cable" || r.URL.Path == "/agent/desired" || r.URL.Path == "/github/callback"
	}
	return false
}

// checkHost refuses requests for any host but MERIDIAN_URL's, except the
// health check, the agents' endpoints and the Next.js server's own calls.
func (d Deps) checkHost(next http.Handler) http.Handler {
	want := d.Config.URL.Hostname()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isHealthCheck(r) || isAgent(r) || d.isInternal(r) || strings.EqualFold(hostName(r.Host), want) {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "Forbidden", http.StatusForbidden)
	})
}

// hostName drops the port from a Host header value.
func hostName(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return strings.Trim(host, "[]")
}

// requireHTTPS redirects explicit http requests to https and adds HSTS, when
// MERIDIAN_URL is https. A request with no X-Forwarded-Proto counts as https.
func (d Deps) requireHTTPS(next http.Handler) http.Handler {
	if !d.Config.HTTPS {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isHealthCheck(r) {
			next.ServeHTTP(w, r)
			return
		}
		if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "http") {
			http.Redirect(w, r, "https://"+d.Config.URL.Host+r.URL.RequestURI(), http.StatusMovedPermanently)
			return
		}
		w.Header().Set("Strict-Transport-Security", hsts)
		next.ServeHTTP(w, r)
	})
}

// requireOrigin refuses changes to /api from any origin but MERIDIAN_URL's,
// unless the request carries the internal token.
func (d Deps) requireOrigin(next http.Handler) http.Handler {
	origin := d.Config.URL.Scheme + "://" + d.Config.URL.Host
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if strings.HasPrefix(r.URL.Path, "/api/") && !d.isInternal(r) && !strings.EqualFold(r.Header.Get("Origin"), origin) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP is the address the request came from: the right-most address in
// X-Forwarded-For and the connection that is not a loopback, private or
// link-local address. What is left of it is whatever the client claimed. When
// every hop is one of those, as on a LAN, it is the furthest: the left-most
// address in X-Forwarded-For, else the connection's. An IPv4-mapped IPv6
// address counts as its IPv4 form.
func clientIP(r *http.Request) string {
	remote := hostName(r.RemoteAddr)
	var forwarded []netip.Addr
	for _, hop := range strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",") {
		if addr, err := netip.ParseAddr(strings.TrimSpace(hop)); err == nil {
			forwarded = append(forwarded, addr.Unmap())
		}
	}
	hops := forwarded
	remoteAddr, remoteErr := netip.ParseAddr(remote)
	if remoteErr == nil {
		remoteAddr = remoteAddr.Unmap()
		hops = append(hops[:len(hops):len(hops)], remoteAddr)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		if addr := hops[i]; !addr.IsLoopback() && !addr.IsPrivate() && !addr.IsLinkLocalUnicast() {
			return addr.String()
		}
	}
	if len(forwarded) > 0 {
		return forwarded[0].String()
	}
	if remoteErr == nil {
		return remoteAddr.String()
	}
	return remote
}

type userKey struct{}
type sessionKey struct{}

// UserFrom returns the signed-in user that authenticate resolved.
func UserFrom(ctx context.Context) (auth.User, bool) {
	u, ok := ctx.Value(userKey{}).(auth.User)
	return u, ok
}

// SessionFrom returns the signed-in user's session.
func SessionFrom(ctx context.Context) (auth.Session, bool) {
	s, ok := ctx.Value(sessionKey{}).(auth.Session)
	return s, ok
}

// publicRoutes are the routes under /api that answer without a session, by
// method and path. Every other path under /api needs one, whether or not a
// handler serves it.
var publicRoutes = map[string]bool{
	"GET /api/session":         true,
	"POST /api/session":        true,
	"DELETE /api/session":      true,
	"GET /api/first_run":       true,
	"POST /api/first_run":      true,
	"POST /api/invites/accept": true,
}

// authenticate is the API's gate, and it fails closed. For every path under
// /api it resumes the session the cookie signs and puts the user and session
// in the context; a request with no session gets 401 before routing unless
// its method and path are in publicRoutes. Everything else, the health check
// and the web server's pages included, passes untouched.
//
// The internal token is not looked at: it never signs anyone in.
func (d Deps) authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			next.ServeHTTP(w, r)
			return
		}
		sess, user, err := d.resume(r)
		switch {
		case err != nil:
			d.Log.Error("resume session failed", "request_id", r.Header.Get(requestIDHeader), "method", r.Method, "path", r.URL.Path, "error", err)
			writeError(w, http.StatusInternalServerError, "Something went wrong.")
			return
		case sess.ID != 0:
			ctx := context.WithValue(r.Context(), userKey{}, user)
			r = r.WithContext(context.WithValue(ctx, sessionKey{}, sess))
		case !publicRoutes[r.Method+" "+r.URL.Path]:
			writeError(w, http.StatusUnauthorized, "Not signed in.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// resume returns the session and user the request's cookie signs in. A zero
// session means signed out.
func (d Deps) resume(r *http.Request) (auth.Session, auth.User, error) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return auth.Session{}, auth.User{}, nil
	}
	id, ok := d.Signer.Verify(c.Value)
	if !ok {
		return auth.Session{}, auth.User{}, nil
	}
	sess, user, err := d.Auth.ResumeSession(r.Context(), id)
	if errors.Is(err, auth.ErrNoSession) {
		return auth.Session{}, auth.User{}, nil
	}
	return sess, user, err
}
