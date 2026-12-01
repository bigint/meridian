package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"github.com/bigint/meridian/server/internal/api"
)

const (
	startingBody = "Meridian is starting. Try again in a moment."
	slowBody     = "Meridian's web server took too long to answer. Try again."
)

// responseHeaderTimeout is how long the proxy waits for the web server's
// response headers. A variable, so a test can shorten it.
var responseHeaderTimeout = 60 * time.Second

// Proxy hands requests to the Next.js server at target. While ready is false,
// or when the server can't be reached, it answers 502 with a plain message,
// and logs why at warn. When the server takes more than 60 seconds to send
// its response headers, it answers 504 instead. publicHTTPS says whether
// MERIDIAN_URL is https, for X-Forwarded-Proto when no proxy in front set it.
// log may be nil.
//
// The proxy doesn't compress: it passes Accept-Encoding through and Next.js
// compresses its own responses. It flushes as data arrives, because pages
// render as a stream.
func Proxy(target *url.URL, ready func() bool, publicHTTPS bool, log *slog.Logger) http.Handler {
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	// A web server that accepts a request and never answers would otherwise
	// hold the browser's request open for as long as the browser waits.
	transport.ResponseHeaderTimeout = responseHeaderTimeout

	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			// Keep what kamal-proxy already put in X-Forwarded-For;
			// SetXForwarded appends the connection's address to it.
			pr.Out.Header["X-Forwarded-For"] = pr.In.Header["X-Forwarded-For"]
			pr.SetXForwarded()
			pr.Out.Host = pr.In.Host
			proto := pr.In.Header.Get("X-Forwarded-Proto")
			if proto == "" {
				proto = "http"
				if publicHTTPS {
					proto = "https"
				}
			}
			pr.Out.Header.Set("X-Forwarded-Proto", proto)
			// The token marks a call from the Next.js server to the API. A
			// browser never gets to send it on.
			pr.Out.Header.Del(api.InternalHeader)
		},
		Transport:     transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			// A browser that went away is not the web server's fault. The
			// path only: a query string may carry anything.
			if !errors.Is(err, context.Canceled) {
				log.Warn("web server request failed", "method", r.Method, "path", r.URL.Path, "error", err)
			}
			if ne, ok := errors.AsType[net.Error](err); ok && ne.Timeout() {
				tooSlow(w)
				return
			}
			starting(w)
		},
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ready() {
			starting(w)
			return
		}
		rp.ServeHTTP(w, r)
	})
}

func starting(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain")
	w.Header().Set("Retry-After", "2")
	w.WriteHeader(http.StatusBadGateway)
	io.WriteString(w, startingBody)
}

func tooSlow(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusGatewayTimeout)
	io.WriteString(w, slowBody)
}
