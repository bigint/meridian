package router

import (
	"context"
	"net"
	"net/http"
	"net/http/httputil"
	"time"

	"github.com/bigint/meridian/torii/internal/accesslog"
)

type ctxKey struct{}

// statusClientClosedRequest is nginx's 499: the client closed the connection
// before the response was ready.
const statusClientClosedRequest = 499

// NewProxy returns a handler that routes by request host to the table's
// current target and logs every proxied request.
func NewProxy(t *Table, log *accesslog.Logger) http.Handler {
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		ResponseHeaderTimeout: 0,
	}
	rp := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			addr, _ := pr.In.Context().Value(ctxKey{}).(string)
			pr.Out.URL.Scheme = "http"
			pr.Out.URL.Host = addr
			pr.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if r.Context().Err() != nil {
				// The client went away; the backend is not at fault. The
				// status is only for the access log: nobody reads it.
				w.WriteHeader(statusClientClosedRequest)
				return
			}
			w.WriteHeader(http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		svc, target, release, ok := t.Acquire(r.Host)
		if !ok {
			http.NotFound(w, r)
			return
		}
		defer release()
		start := time.Now()
		rw := &recorder{ResponseWriter: w}
		// ReverseProxy panics with http.ErrAbortHandler when the response copy
		// fails (client went away); log first, then let the panic continue.
		defer func() {
			p := recover()
			log.Request(r, svc, rw.statusCode(), rw.bytes, time.Since(start))
			if p != nil {
				panic(p)
			}
		}()
		rp.ServeHTTP(rw, r.WithContext(contextWith(r, target.Addr)))
	})
}

type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *recorder) WriteHeader(code int) {
	if r.status == 0 || r.status < 200 { // keep the final status, not a 1xx
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

func (r *recorder) statusCode() int {
	if r.status == 0 {
		return http.StatusOK
	}
	return r.status
}

// Unwrap lets http.ResponseController reach flush and hijack.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func contextWith(r *http.Request, addr string) context.Context {
	return context.WithValue(r.Context(), ctxKey{}, addr)
}
