// Package accesslog writes one JSON line per proxied request, in the shape
// Meridian's traffic view reads.
package accesslog

import (
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/bigint/meridian/torii/internal/service"
)

// Logger writes request lines. It is safe for concurrent use.
type Logger struct {
	l *slog.Logger
}

// New returns a Logger writing JSON lines to w.
func New(w io.Writer) *Logger {
	return &Logger{l: slog.New(slog.NewJSONHandler(w, nil))}
}

// Request logs one finished request. duration is written as integer nanoseconds.
func (l *Logger) Request(r *http.Request, s service.Service, status int, respBytes int64, took time.Duration, trusted bool) {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	reqLen := r.ContentLength
	if reqLen < 0 {
		reqLen = 0
	}
	attrs := []slog.Attr{
		slog.String("service", s.Name),
		slog.String("target", s.Target),
		slog.String("host", hostOnly(r.Host)),
		slog.String("path", r.URL.Path),
		slog.String("query", r.URL.RawQuery),
		slog.String("method", r.Method),
		slog.Int("status", status),
		slog.Int64("duration", int64(took)),
		slog.String("remote_addr", remoteIP(r.RemoteAddr)),
		slog.String("client_ip", clientIP(r, trusted)),
		slog.String("country", country(r, trusted)),
		slog.Int64("req_content_length", reqLen),
		slog.Int64("resp_content_length", respBytes),
		slog.String("user_agent", r.UserAgent()),
		slog.String("proto", r.Proto),
		slog.String("scheme", scheme),
	}
	if trusted {
		attrs = append(attrs, slog.String("cf_ray", r.Header.Get("CF-Ray")))
	} else {
		attrs = append(attrs, slog.String("cf_ray", ""))
	}
	for _, h := range s.LogRequestHeaders {
		if v := r.Header.Get(h); v != "" {
			key := "req_" + strings.ReplaceAll(strings.ToLower(h), "-", "_")
			attrs = append(attrs, slog.String(key, v))
		}
	}
	l.l.LogAttrs(r.Context(), slog.LevelInfo, "Request", attrs...)
}

func remoteIP(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}

func hostOnly(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

// clientIP is the address the request came from: Cloudflare's header, else
// the first X-Forwarded-For entry, else the peer. Only a trusted proxy's
// headers count; anyone else is the peer.
func clientIP(r *http.Request, trusted bool) string {
	if !trusted {
		return remoteIP(r.RemoteAddr)
	}
	if v := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); v != "" {
		return v
	}
	if v, _, _ := strings.Cut(r.Header.Get("X-Forwarded-For"), ","); strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return remoteIP(r.RemoteAddr)
}

// country is Cloudflare's two-letter country, empty when absent or unknown.
func country(r *http.Request, trusted bool) string {
	if !trusted {
		return ""
	}
	c := strings.TrimSpace(r.Header.Get("CF-IPCountry"))
	if strings.EqualFold(c, "XX") {
		return ""
	}
	return c
}
