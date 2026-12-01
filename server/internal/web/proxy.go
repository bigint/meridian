package web

import (
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
)

const (
	// internalHeader carries the token that marks a call from the Next.js
	// server to the API. A browser never gets to send it on.
	internalHeader = "X-Meridian-Internal"
	startingBody   = "Meridian is starting. Try again in a moment."
)

// Proxy hands requests to the Next.js server at target. While ready is false,
// or when the server can't be reached, it answers 502 with a plain message.
// publicHTTPS says whether MERIDIAN_URL is https, for X-Forwarded-Proto when
// no proxy in front set it.
//
// The proxy doesn't compress: it passes Accept-Encoding through and Next.js
// compresses its own responses. It flushes as data arrives, because pages
// render as a stream.
func Proxy(target *url.URL, ready func() bool, publicHTTPS bool) http.Handler {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true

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
			pr.Out.Header.Del(internalHeader)
		},
		Transport:     transport,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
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
