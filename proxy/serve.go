// SO_REUSEPORT lets a new proxy start beside the old one; it binds the control socket last to take
// over.

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"github.com/bigint/meridian/proto"
)

var (
	tunnelListen = netip.AddrPortFrom(netip.IPv4Unspecified(), 8080)
	// peerListen serves only this node's own services, so a forwarded request never goes round.
	peerListen = netip.AddrPortFrom(netip.IPv4Unspecified(), proto.ProxyPeerPort)
)

const (
	// headerReadTimeout also closes an idle keep-alive connection.
	headerReadTimeout = 10 * time.Second
	// keepAliveIdle: so a vanished client gives back an idle WebSocket's two connections in
	// minutes.
	keepAliveIdle     = 60 * time.Second
	keepAliveInterval = 15 * time.Second
	// acceptBackoff: after an accept fails for want of fds, so the loop doesn't spin.
	acceptBackoff = 100 * time.Millisecond
	// listenBacklog is how many connections may wait to be accepted.
	listenBacklog = 1024
)

var errControlStopped = errors.New("the control socket stopped serving")

// serve serves until ctx ends. If the control server stops first, it shuts down the same way and
// fails, so it is restarted.
func serve(ctx context.Context, log *AccessLog) error {
	loaded, err := load()
	if err != nil {
		return fmt.Errorf("load state: %w", err)
	}

	raiseNofile()
	tunnel, err := listen(tunnelListen)
	if err != nil {
		return err
	}
	peer, err := listen(peerListen)
	if err != nil {
		tunnel.Close()
		return err
	}
	// Last: once it answers here, it takes connections.
	control, socket, err := listenSocket(proto.Socket)
	if err != nil {
		tunnel.Close()
		peer.Close()
		return err
	}

	transport := newTransport()
	tunnelProxy, peerProxy := loaded.proxies(transport, log)
	listening := newListening(tunnel, tunnelProxy, peer, peerProxy)

	controlServer := &http.Server{
		Handler:  loaded.controlState().Handler(),
		ErrorLog: debugLog(),
	}
	controlEnded := make(chan error, 1)
	go func() {
		controlEnded <- controlServer.Serve(control)
	}()

	slog.Info("meridian-proxy started",
		"version", proto.Version(),
		"tunnel", tunnelListen.String(),
		"peers", peerListen.String(),
		"socket", proto.Socket,
	)

	listening.serve()
	// Stop on shutdown or when the control server stops; connections finish what's in flight.
	var controlErr error
	controlStopped := false
	select {
	case <-ctx.Done():
	case controlErr = <-controlEnded:
		controlStopped = true
	}
	// At shutdown it ends beside the listeners; before, it failed.
	controlFailed := controlStopped && ctx.Err() == nil
	if shutdown(listening, controlServer) {
		if !controlStopped {
			controlErr = <-controlEnded
		}
		if controlErr != nil && !errors.Is(controlErr, http.ErrServerClosed) {
			slog.Error("control socket failed", "error", controlErr)
		}
	}
	removeSocket(proto.Socket, socket)
	if controlFailed {
		return errControlStopped
	}
	return nil
}

// Loaded is the proxy's state as read from disk at start.
type Loaded struct {
	Table  *Table
	Remote *Remote
	Peers  *KnownPeers
	Hop    *Hop
}

func load() (*Loaded, error) {
	// Restored without health checks: the containers may still be starting.
	table := newTable()
	services, err := loadServices()
	if err != nil {
		return nil, err
	}
	for _, service := range services {
		table.Swap(service)
	}
	peering, err := loadPeering()
	if err != nil {
		return nil, err
	}
	remote := newRemote()
	remote.Set(peering.Routes)
	return &Loaded{
		Table:  table,
		Remote: remote,
		Peers:  newKnownPeers(peering.Peers),
		Hop:    newHop(peering.Region, peering.Name),
	}, nil
}

func (l *Loaded) proxies(transport *http.Transport, log *AccessLog) (tunnel, peer *Proxy) {
	tunnel = newProxy(l.Table, l.Hop, transport, log, &Connector{})
	tunnel.Remote = l.Remote
	peer = newProxy(l.Table, l.Hop, transport, log, l.Peers)
	return tunnel, peer
}

func (l *Loaded) controlState() *ControlState {
	return &ControlState{
		Table:    l.Table,
		Remote:   l.Remote,
		Peers:    l.Peers,
		Hop:      l.Hop,
		Health:   newHealthClient(),
		Changes:  newContextLock(),
		Services: newServiceLocks(),
		Instance: os.Getenv(proto.InstanceEnv),
	}
}

// shutdown gives connections, and the control server, proto.ShutdownGrace to finish, then cuts
// them. It is whether they finished in time.
func shutdown(listening *Listening, control *http.Server) bool {
	grace, cancel := context.WithTimeout(context.Background(), proto.ShutdownGrace)
	defer cancel()
	var wg sync.WaitGroup
	for _, server := range listening.Servers {
		wg.Go(func() { _ = server.Shutdown(grace) })
	}
	wg.Go(func() { _ = control.Shutdown(grace) })
	wg.Wait()
	if grace.Err() == nil {
		return true
	}
	slog.Warn(fmt.Sprintf("connections still open after %s; closing them", proto.ShutdownGrace))
	for _, server := range listening.Servers {
		_ = server.Close()
	}
	_ = control.Close()
	// Requests cut short write their lines, with 499.
	for _, proxy := range listening.Proxies {
		proxy.Handlers.Wait()
	}
	return false
}

// debugLog sends net/http's own complaints, such as a connection that ended with an error, to the
// debug log.
func debugLog() *log.Logger {
	return slog.NewLogLogger(slog.Default().Handler(), slog.LevelDebug)
}

// listen binds addr with SO_REUSEPORT, so a new proxy can listen beside the old one.
func listen(addr netip.AddrPort) (net.Listener, error) {
	listener, err := listenReusePort(addr)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", addr, err)
	}
	return listener, nil
}

func listenReusePort(addr netip.AddrPort) (net.Listener, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_STREAM, 0)
	if err != nil {
		return nil, os.NewSyscallError("socket", err)
	}
	unix.CloseOnExec(fd)
	// The listener gets its own copy of the descriptor; this one is closed either way.
	file := os.NewFile(uintptr(fd), addr.String())
	defer file.Close()
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); err != nil {
		return nil, os.NewSyscallError("setsockopt", err)
	}
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEPORT, 1); err != nil {
		return nil, os.NewSyscallError("setsockopt", err)
	}
	if err := unix.SetNonblock(fd, true); err != nil {
		return nil, os.NewSyscallError("setnonblock", err)
	}
	sockaddr := &unix.SockaddrInet4{Port: int(addr.Port()), Addr: addr.Addr().As4()}
	if err := unix.Bind(fd, sockaddr); err != nil {
		return nil, os.NewSyscallError("bind", err)
	}
	if err := unix.Listen(fd, listenBacklog); err != nil {
		return nil, os.NewSyscallError("listen", err)
	}
	return net.FileListener(file)
}

// SocketID tells our socket from one bound in its place, should that reuse the inode number.
type SocketID struct {
	Dev       uint64
	Ino       uint64
	Ctime     int64
	CtimeNsec int64
}

func socketID(path string) (SocketID, error) {
	var stat unix.Stat_t
	if err := unix.Stat(path, &stat); err != nil {
		return SocketID{}, &fs.PathError{Op: "stat", Path: path, Err: err}
	}
	return SocketID{
		Dev:       uint64(stat.Dev),
		Ino:       uint64(stat.Ino),
		Ctime:     int64(stat.Ctim.Sec),
		CtimeNsec: int64(stat.Ctim.Nsec),
	}, nil
}

// listenSocket binds the control socket at path, in place of any there, and is its SocketID.
func listenSocket(path string) (*net.UnixListener, SocketID, error) {
	listener, id, err := bindSocket(path)
	if err != nil {
		return nil, SocketID{}, fmt.Errorf("control socket %s: %w", path, err)
	}
	return listener, id, nil
}

func bindSocket(path string) (*net.UnixListener, SocketID, error) {
	if dir := filepath.Dir(path); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, SocketID{}, err
		}
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, SocketID{}, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, SocketID{}, err
	}
	// Removing it is removeSocket's call: a proxy that took over has its own there.
	listener.SetUnlinkOnClose(false)
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		return nil, SocketID{}, err
	}
	id, err := socketID(path)
	if err != nil {
		listener.Close()
		return nil, SocketID{}, err
	}
	return listener, id, nil
}

// removeSocket leaves the socket when a proxy that took over has bound its own there.
func removeSocket(path string, ours SocketID) {
	id, err := socketID(path)
	if err != nil || id != ours {
		return
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("remove control socket", "error", err)
	}
}

// Listening is the tunnel's and the peers' listeners, each with its server and proxy.
type Listening struct {
	Servers   []*http.Server
	Proxies   []*Proxy
	listeners []*GatedListener
}

func newListening(tunnel net.Listener, tunnelProxy *Proxy, peer net.Listener, peerProxy *Proxy) *Listening {
	listening := &Listening{}
	for _, pair := range []struct {
		listener net.Listener
		proxy    *Proxy
	}{{tunnel, tunnelProxy}, {peer, peerProxy}} {
		listening.Servers = append(listening.Servers, newServer(pair.proxy))
		listening.Proxies = append(listening.Proxies, pair.proxy)
		listening.listeners = append(listening.listeners, newGatedListener(pair.listener, pair.proxy))
	}
	return listening
}

// serve starts accepting on both listeners.
func (l *Listening) serve() {
	for i, server := range l.Servers {
		listener := l.listeners[i]
		go listener.accept()
		go func() { _ = server.Serve(listener) }()
	}
}

// newServer speaks HTTP/1 only: Cloudflare's connector and other nodes' proxies speak it.
func newServer(proxy *Proxy) *http.Server {
	return &http.Server{
		Handler:                      proxy,
		ReadHeaderTimeout:            headerReadTimeout,
		IdleTimeout:                  headerReadTimeout,
		ErrorLog:                     debugLog(),
		DisableGeneralOptionsHandler: true,
	}
}

// GatedListener hands its server only connections from peers its proxy admits. A peer its
// listener doesn't admit, such as another project's container, is closed on unanswered: it must
// not reach a service by its Host, past Cloudflare and with headers of its own making.
type GatedListener struct {
	inner   net.Listener
	proxy   *Proxy
	conns   chan net.Conn
	done    chan struct{}
	closing sync.Once
}

func newGatedListener(inner net.Listener, proxy *Proxy) *GatedListener {
	return &GatedListener{
		inner: inner,
		proxy: proxy,
		conns: make(chan net.Conn),
		done:  make(chan struct{}),
	}
}

func (l *GatedListener) accept() {
	for {
		conn, err := l.inner.Accept()
		if err != nil {
			select {
			case <-l.done:
				return
			default:
			}
			if errors.Is(err, net.ErrClosed) {
				return
			}
			if outOfFDs(err) {
				slog.Warn("accept failed", "error", err)
				time.Sleep(acceptBackoff)
				continue
			}
			// A client that reset before it was accepted, and the like.
			slog.Debug("accept failed", "error", err)
			continue
		}
		// Nagle only adds latency here, and without keep-alive a vanished peer shows only on a
		// write.
		if tcp, ok := conn.(*net.TCPConn); ok {
			_ = tcp.SetNoDelay(true)
			_ = tcp.SetKeepAliveConfig(net.KeepAliveConfig{
				Enable:   true,
				Idle:     keepAliveIdle,
				Interval: keepAliveInterval,
				Count:    -1,
			})
		}
		go l.admit(conn)
	}
}

func (l *GatedListener) admit(conn net.Conn) {
	peer := peerAddr(conn.RemoteAddr().String())
	if !l.proxy.Admits(peer) {
		slog.Debug("closed a connection from a peer this listener doesn't serve", "peer", conn.RemoteAddr().String())
		conn.Close()
		return
	}
	select {
	case l.conns <- conn:
	case <-l.done:
		conn.Close()
	}
}

func (l *GatedListener) Accept() (net.Conn, error) {
	select {
	case conn := <-l.conns:
		return conn, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *GatedListener) Close() error {
	var err error
	l.closing.Do(func() {
		close(l.done)
		err = l.inner.Close()
	})
	return err
}

func (l *GatedListener) Addr() net.Addr {
	return l.inner.Addr()
}
