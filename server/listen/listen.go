// Package listen serves the HTTP API with a header read timeout and a hard cut-off after the drain.
package listen

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"
)

const headerReadTimeout = 10 * time.Second

// How long to wait after a failed accept, most likely for want of file descriptors.
const acceptBackoff = 100 * time.Millisecond

// Serve answers on listener until ctx is cancelled, then lets requests finish for up to grace
// before it cuts them off. Upgraded connections (WebSockets) are their handlers' to close, not the
// drain's.
func Serve(ctx context.Context, listener net.Listener, handler http.Handler, grace time.Duration) {
	// HTTP/1 only: the HTTPS in front, Vite's dev proxy and the probes speak it.
	var protocols http.Protocols
	protocols.SetHTTP1(true)
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: headerReadTimeout,
		// The header read timeout runs while a kept-alive connection waits for its next request too.
		IdleTimeout: headerReadTimeout,
		Protocols:   &protocols,
		ErrorLog:    slog.NewLogLogger(slog.Default().Handler(), slog.LevelError),
	}
	served := make(chan struct{})
	go func() {
		defer close(served)
		// Ends when Shutdown closes the listener.
		_ = server.Serve(retryAccept{listener})
	}()

	<-ctx.Done()
	drain, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	if err := server.Shutdown(drain); err != nil {
		_ = server.Close()
		slog.Warn("requests were still running; cut them off")
	}
	<-served
}

// Keeps accepting after an error, as long as the listener is open.
type retryAccept struct {
	net.Listener
}

func (l retryAccept) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err == nil {
			return conn, nil
		}
		if errors.Is(err, net.ErrClosed) {
			return nil, err
		}
		slog.Warn("accept failed", "error", err.Error())
		time.Sleep(acceptBackoff)
	}
}
