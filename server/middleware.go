package main

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/httpapi"
)

const hstsValue = "max-age=63072000; includeSubDomains"

// site is what the checks compare a request with: where Meridian is reached.
type site struct {
	host   string
	origin string
	https  bool
}

// siteChecks wraps the routes in the site's checks and headers. The outermost runs first:
// requests are logged, then get nosniff, then the host check, HSTS and the origin check.
func siteChecks(next http.Handler, cfg *config.Config) http.Handler {
	s := site{
		host:   cfg.URL.Hostname(),
		origin: cfg.URL.Scheme + "://" + cfg.URL.Host,
		https:  cfg.HTTPS,
	}
	handler := requireOrigin(s, next)
	handler = hsts(s, handler)
	handler = checkHost(s, handler)
	handler = noSniff(handler)
	return logRequests(handler)
}

// loggedResponse notes the first final status a handler sends. An upgrade is logged as its 101
// goes out, since its handler returns only when the connection closes.
type loggedResponse struct {
	http.ResponseWriter
	status int
	log    func(status int)
}

func (l *loggedResponse) WriteHeader(status int) {
	if l.status == 0 && (status >= 200 || status == http.StatusSwitchingProtocols) {
		l.status = status
		if status == http.StatusSwitchingProtocols {
			l.log(status)
		}
	}
	l.ResponseWriter.WriteHeader(status)
}

func (l *loggedResponse) Write(data []byte) (int, error) {
	if l.status == 0 {
		l.status = http.StatusOK
	}
	return l.ResponseWriter.Write(data)
}

// Unwrap lets a WebSocket reach the connection, to hijack it.
func (l *loggedResponse) Unwrap() http.ResponseWriter {
	return l.ResponseWriter
}

// logRequests gives each request an ID and logs it when it is answered. It never logs a query
// string, header, cookie or body.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := newRequestID()
		r.Header.Set(httpapi.RequestIDHeader, id)
		w.Header().Set(httpapi.RequestIDHeader, id)
		if isHealthCheck(r) {
			next.ServeHTTP(w, r)
			return
		}
		method := r.Method
		path := httpapi.LoggablePath(r.URL.EscapedPath())
		out := &loggedResponse{ResponseWriter: w, log: func(status int) {
			slog.Info("request",
				"request_id", id,
				"method", method,
				"path", path,
				"status", status,
				"duration", time.Since(start).String())
		}}
		next.ServeHTTP(out, r)
		if out.status != http.StatusSwitchingProtocols {
			out.log(cmp.Or(out.status, http.StatusOK))
		}
	})
}

func newRequestID() string {
	var bytes [16]byte
	_, _ = rand.Read(bytes[:])
	return hex.EncodeToString(bytes[:])
}

func noSniff(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// checkHost refuses a request for another host name, against DNS rebinding. /up and the /agent/
// paths skip it: they carry no cookie, so DNS rebinding can't hurt them.
func checkHost(s site, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed := isHealthCheck(r) ||
			strings.HasPrefix(r.URL.Path, "/agent/") ||
			strings.EqualFold((&url.URL{Host: r.Host}).Hostname(), s.host)
		if !allowed {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func hsts(s site, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.https && !isHealthCheck(r) {
			w.Header().Set("Strict-Transport-Security", hstsValue)
		}
		next.ServeHTTP(w, r)
	})
}

// requireOrigin refuses an API request that changes something unless the browser says it comes
// from Meridian's own pages.
func requireOrigin(s site, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		safe := r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions
		if !safe && strings.HasPrefix(r.URL.Path, "/api/") {
			origin := r.Header.Values("Origin")
			if len(origin) == 0 || !strings.EqualFold(origin[0], s.origin) {
				http.Error(w, "Forbidden", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func isHealthCheck(r *http.Request) bool {
	return r.URL.Path == "/up" && (r.Method == http.MethodGet || r.Method == http.MethodHead)
}
