package main

import (
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/config"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
)

const (
	hstsValue = "max-age=63072000; includeSubDomains"
	// The longest request ID a client may choose; a longer one is replaced.
	maxRequestID = 255
)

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

// hookedResponse calls before once, just before the status goes out, so a middleware can add
// headers after the handler ran.
type hookedResponse struct {
	http.ResponseWriter
	status int
	wrote  bool
	before func(status int, header http.Header)
}

func (h *hookedResponse) WriteHeader(status int) {
	final := status >= 200 || status == http.StatusSwitchingProtocols
	if final && !h.wrote {
		h.wrote = true
		h.status = status
		h.before(status, h.Header())
	}
	h.ResponseWriter.WriteHeader(status)
}

func (h *hookedResponse) Write(data []byte) (int, error) {
	if !h.wrote {
		h.WriteHeader(http.StatusOK)
	}
	return h.ResponseWriter.Write(data)
}

// Unwrap lets http.ResponseController reach the connection, to hijack it for a WebSocket.
func (h *hookedResponse) Unwrap() http.ResponseWriter {
	return h.ResponseWriter
}

// Flush passes on, for streamed answers.
func (h *hookedResponse) Flush() {
	if !h.wrote {
		h.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(h.ResponseWriter).Flush()
}

// serveHooked serves r with next, calling before just before the status goes out, even when next
// wrote nothing. It is the status sent.
func serveHooked(next http.Handler, w http.ResponseWriter, r *http.Request, before func(status int, header http.Header)) int {
	out := &hookedResponse{ResponseWriter: w, before: before}
	next.ServeHTTP(out, r)
	if !out.wrote {
		out.WriteHeader(http.StatusOK)
	}
	return out.status
}

// logRequests gives each request an ID and logs it when it is answered. It never logs a query
// string, header, cookie or body.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get(httpapi.RequestIDHeader)
		if !wellFormedID(id) {
			id = newRequestID()
		}
		r.Header.Set(httpapi.RequestIDHeader, id)
		quiet := isHealthCheck(r)
		method := r.Method
		path := httpapi.LoggablePath(r.URL.EscapedPath())
		logged := false
		log := func(status int) {
			if quiet || logged {
				return
			}
			logged = true
			slog.Info("request",
				"request_id", id,
				"method", method,
				"path", path,
				"status", status,
				"duration", time.Since(start).String())
		}
		status := serveHooked(next, w, r, func(status int, header http.Header) {
			header.Set(httpapi.RequestIDHeader, id)
			// An upgraded connection's answer is its last: it is logged as it goes out.
			if status == http.StatusSwitchingProtocols {
				log(status)
			}
		})
		log(status)
	})
}

// wellFormedID is whether a client's request ID is letters, digits and dashes, of a sane length.
func wellFormedID(id string) bool {
	if id == "" || len(id) > maxRequestID {
		return false
	}
	for i := range len(id) {
		b := id[i]
		alnum := 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9'
		if !alnum && b != '-' {
			return false
		}
	}
	return true
}

func newRequestID() string {
	var bytes [16]byte
	_, _ = rand.Read(bytes[:])
	return hex.EncodeToString(bytes[:])
}

func noSniff(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveHooked(next, w, r, func(_ int, header http.Header) {
			header.Set("X-Content-Type-Options", "nosniff")
		})
	})
}

// checkHost refuses a request for another host name, against DNS rebinding. /up and the agent
// endpoints skip it: they send no cookie, so DNS rebinding can't hurt them.
func checkHost(s site, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowed := isHealthCheck(r) ||
			isAgent(r.Method, r.URL.Path) ||
			strings.EqualFold(hostName(r.Host), s.host)
		if !allowed {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func hsts(s site, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.https || isHealthCheck(r) {
			next.ServeHTTP(w, r)
			return
		}
		serveHooked(next, w, r, func(_ int, header http.Header) {
			header.Set("Strict-Transport-Security", hstsValue)
		})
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

// isAgent is whether a request is for an endpoint nodes, builders and other replicas call.
func isAgent(method string, path string) bool {
	if strings.HasPrefix(path, "/agent/builds/") {
		return method == http.MethodPost || method == http.MethodGet
	}
	// Another replica, at the address it dials, fetching a moved volume this one keeps.
	if strings.HasPrefix(path, "/agent/peer/volumes/") {
		return method == http.MethodGet
	}
	// A node sending or taking a moved volume.
	if strings.HasPrefix(path, "/agent/volumes/") {
		return method == http.MethodPut || method == http.MethodGet || method == http.MethodPost
	}
	switch method {
	case http.MethodPost:
		return path == proto.SnapshotsPath || path == proto.TelemetryPath ||
			path == proto.ReportsPath || path == "/agent/join"
	case http.MethodGet:
		return path == proto.ControlPath || path == proto.NodePath || path == hub.PeerPath
	case http.MethodPut:
		return path == proto.NodePath
	}
	return false
}

// hostName is the Host header without its port.
func hostName(host string) string {
	if rest, ok := strings.CutPrefix(host, "["); ok {
		addr, _, found := strings.Cut(rest, "]")
		if !found {
			return rest
		}
		return addr
	}
	name, port, found := strings.Cut(host, ":")
	// More than one colon is a bare IPv6 address, with no port.
	if found && !strings.Contains(port, ":") {
		return name
	}
	return host
}
