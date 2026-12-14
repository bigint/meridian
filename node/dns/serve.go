package dns

import (
	"context"
	"log/slog"
	"net"
	"net/netip"
	"sync/atomic"
	"time"
)

const (
	maxForwards    = 128
	maxConnections = 64
	idleTimeout    = 10 * time.Second
	// So a listener that keeps failing doesn't spin.
	errorPause = 50 * time.Millisecond
)

func serveUDP(ctx context.Context, socket *net.UDPConn, clients netip.Prefix, tables *atomic.Pointer[table]) {
	permits := make(chan struct{}, maxForwards)
	buf := make([]byte, maxMessage)
	for {
		length, peer, err := socket.ReadFromUDPAddrPort(buf)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			slog.Debug("private DNS: receive: " + err.Error())
			pause(ctx)
			continue
		}
		if !clients.Contains(peer.Addr().Unmap()) {
			continue
		}
		query := buf[:length]
		current := tables.Load()
		answer, forward := reply(query, current, peer.Addr(), true)
		if answer != nil {
			send(socket, answer, peer)
		}
		if !forward {
			continue
		}
		select {
		case permits <- struct{}{}:
		default:
			if failed := servfail(query); failed != nil {
				send(socket, failed, peer)
			}
			continue
		}
		query = append([]byte(nil), query...)
		go func() {
			defer func() { <-permits }()
			answer := forwardUDP(query, current.Upstreams)
			// Stopping: no answer at all.
			if ctx.Err() != nil {
				return
			}
			if answer == nil {
				answer = servfail(query)
			}
			if answer != nil {
				send(socket, answer, peer)
			}
		}()
	}
}

func send(socket *net.UDPConn, answer []byte, peer netip.AddrPort) {
	if _, err := socket.WriteToUDPAddrPort(answer, peer); err != nil {
		slog.Debug("private DNS: answer " + peer.String() + ": " + err.Error())
	}
}

func serveTCP(ctx context.Context, listener *net.TCPListener, clients netip.Prefix, tables *atomic.Pointer[table]) {
	permits := make(chan struct{}, maxConnections)
	for {
		conn, err := listener.AcceptTCP()
		if ctx.Err() != nil {
			if conn != nil {
				conn.Close()
			}
			return
		}
		if err != nil {
			slog.Debug("private DNS: accept: " + err.Error())
			pause(ctx)
			continue
		}
		peer := conn.RemoteAddr().(*net.TCPAddr).AddrPort().Addr()
		if !clients.Contains(peer.Unmap()) {
			conn.Close()
			continue
		}
		select {
		case permits <- struct{}{}:
		default:
			conn.Close()
			continue
		}
		go func() {
			defer func() { <-permits }()
			defer conn.Close()
			stop := context.AfterFunc(ctx, func() { conn.Close() })
			defer stop()
			serveConnection(conn, peer, tables)
		}()
	}
}

func serveConnection(conn *net.TCPConn, client netip.Addr, tables *atomic.Pointer[table]) {
	for {
		if err := conn.SetReadDeadline(time.Now().Add(idleTimeout)); err != nil {
			return
		}
		query, err := readMessage(conn)
		if err != nil {
			return
		}
		current := tables.Load()
		answer, forward := reply(query, current, client, false)
		if forward {
			answer = forwardTCP(query, current.Upstreams)
			if answer == nil {
				answer = servfail(query)
			}
		}
		if answer == nil {
			return
		}
		if err := conn.SetWriteDeadline(time.Now().Add(idleTimeout)); err != nil {
			return
		}
		if err := writeMessage(conn, answer); err != nil {
			return
		}
	}
}

func pause(ctx context.Context) {
	timer := time.NewTimer(errorPause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-timer.C:
	}
}
