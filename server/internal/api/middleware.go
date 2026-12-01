package api

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"
)

// hsts is the Strict-Transport-Security value Rails sends today.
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

// logRequests writes one line per request: method, path, status, duration.
// Never a query string, header, cookie or body.
func (d Deps) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		if rec.status == 0 {
			rec.status = http.StatusOK
		}
		d.Log.Info("request", "method", r.Method, "path", r.URL.Path, "status", rec.status, "duration", time.Since(start))
	})
}

// noSniff tells browsers to trust every response's Content-Type, as Rails
// did.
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

// checkHost refuses requests for any host but MERIDIAN_URL's, except the
// health check and the Next.js server's own calls.
func (d Deps) checkHost(next http.Handler) http.Handler {
	want := d.Config.URL.Hostname()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isHealthCheck(r) || d.isInternal(r) || strings.EqualFold(hostName(r.Host), want) {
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

// clientIP is the address the request came from, as Rails' remote_ip picks
// it: the right-most address in X-Forwarded-For and the connection that is not
// a loopback, private or link-local address. What is left of it is whatever
// the client claimed. When every hop is one of those, as on a LAN, it is the
// furthest: the left-most address in X-Forwarded-For, else the connection's.
// An IPv4-mapped IPv6 address counts as its IPv4 form.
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
