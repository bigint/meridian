// SO_REUSEPORT lets a new proxy start beside the old one; it binds the control socket last to take
// over.

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/proxy/geodns"
)

var (
	// peerListen serves only this node's own services, so a forwarded request never goes round.
	peerListen = netip.AddrPortFrom(netip.IPv4Unspecified(), proto.ProxyPeerPort)
	// Visitors, sent here from the server's public address on an edge.
	httpListen  = netip.AddrPortFrom(netip.IPv4Unspecified(), 80)
	httpsListen = netip.AddrPortFrom(netip.IPv4Unspecified(), 443)
	dnsListen   = netip.AddrPortFrom(netip.IPv4Unspecified(), 53)
)

const (
	// headerReadTimeout also closes an idle keep-alive connection.
	headerReadTimeout = 10 * time.Second
	// publicIdle: a visitor's browser keeps its connection for the next page.
	publicIdle = 75 * time.Second
	// keepAliveIdle: so a vanished client gives back an idle WebSocket's two connections in
	// minutes.
	keepAliveIdle     = 60 * time.Second
	keepAliveInterval = 15 * time.Second
	// maxHeaderBytes is a request's line and headers. Browsers and other proxies stop at 8 to 32 KB,
	// so this refuses only what no app behind them would get.
	maxHeaderBytes = 64 << 10
	// maxStreams is one HTTP/2 connection's requests at once, the least the standard advises: a page
	// loads as fast, and one connection can't open requests without end.
	maxStreams = 100
	// acceptBackoff: after an accept fails for want of fds, so the loop doesn't spin.
	acceptBackoff = 100 * time.Millisecond
)

var errControlStopped = errors.New("the control socket stopped serving")

// serve serves until ctx ends. If the control server stops first, it shuts down the same way and
// fails, so it is restarted.
func serve(ctx context.Context, log *AccessLog) error {
	loaded, err := load()
	if err != nil {
		return fmt.Errorf("load state: %w", err)
	}

	var bound []net.Listener
	closeBound := func() {
		for _, listener := range bound {
			listener.Close()
		}
	}
	for _, addr := range []netip.AddrPort{peerListen, httpListen, httpsListen} {
		listener, err := listen(addr)
		if err != nil {
			closeBound()
			return err
		}
		bound = append(bound, listener)
	}
	dns, err := listenDNS(dnsListen)
	if err != nil {
		closeBound()
		return err
	}
	// Last: once it answers here, it takes connections.
	control, socket, err := listenSocket()
	if err != nil {
		closeBound()
		dns.Close()
		return err
	}

	transport := newTransport()
	proxies := loaded.proxies(transport, log)
	listening := newListening(bound, proxies, loaded.Certs)
	go dns.Serve(loaded.Zone, loaded.Locator)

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
		"peers", peerListen.String(),
		"http", httpListen.String(),
		"https", httpsListen.String(),
		"dns", dnsListen.String(),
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
	dns.Close()
	removeSocket(socket)
	if controlFailed {
		return errControlStopped
	}
	return nil
}

// Loaded is the proxy's state as read from disk at start.
type Loaded struct {
	Table   *Table
	Remote  *Remote
	Peers   *KnownPeers
	Hop     *Hop
	Side    *Side
	Zone    *Zone
	Certs   *CertStore
	Locator geodns.Locator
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
	certs, err := newCertStore(certsDir)
	if err != nil {
		return nil, err
	}
	locator, err := geodns.OpenLocator(geoipFile)
	if err != nil {
		slog.Warn("no country database: visitors aren't placed", "error", err)
		locator, _ = geodns.OpenLocator("")
	}
	return &Loaded{
		Table:   table,
		Remote:  remote,
		Peers:   newKnownPeers(peering.Peers),
		Hop:     newHop(peering.Region, peering.Name),
		Side:    newSide(peering),
		Zone:    newZone(peering),
		Certs:   certs,
		Locator: locator,
	}, nil
}

// geoipFile is the country database the image carries.
const geoipFile = "/usr/share/meridian/geoip.mmdb"

// proxies are the peers', and the visitors' over HTTP and HTTPS, in the order the listeners were
// bound.
func (l *Loaded) proxies(transport *http.Transport, log *AccessLog) []*Proxy {
	challenges := newChallengeClient()
	peer := newProxy(l.Table, l.Hop, transport, log, l.Peers)
	peer.Locator = l.Locator
	public := func(tls bool) *Proxy {
		proxy := newProxy(l.Table, l.Hop, transport, log, Anyone{})
		proxy.Remote = l.Remote
		proxy.Side = l.Side
		proxy.Challenges = challenges
		proxy.Public = true
		proxy.TLS = tls
		proxy.Locator = l.Locator
		return proxy
	}
	return []*Proxy{peer, public(false), public(true)}
}

func (l *Loaded) controlState() *ControlState {
	return &ControlState{
		Table:    l.Table,
		Remote:   l.Remote,
		Peers:    l.Peers,
		Hop:      l.Hop,
		Side:     l.Side,
		Zone:     l.Zone,
		Certs:    l.Certs,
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
	config := net.ListenConfig{Control: reusePort}
	return config.Listen(context.Background(), "tcp4", addr.String())
}

func reusePort(network, address string, raw syscall.RawConn) error {
	var set error
	err := raw.Control(func(fd uintptr) {
		set = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
	})
	if err != nil {
		return err
	}
	return set
}

// SocketID tells our socket from one bound in its place, should that reuse the inode number.
type SocketID struct {
	Dev       uint64
	Ino       uint64
	Ctime     int64
	CtimeNsec int64
}

func socketID() (SocketID, error) {
	var stat unix.Stat_t
	if err := unix.Stat(proto.Socket, &stat); err != nil {
		return SocketID{}, &fs.PathError{Op: "stat", Path: proto.Socket, Err: err}
	}
	return SocketID{
		Dev:       uint64(stat.Dev),
		Ino:       uint64(stat.Ino),
		Ctime:     int64(stat.Ctim.Sec),
		CtimeNsec: int64(stat.Ctim.Nsec),
	}, nil
}

// listenSocket binds the control socket at proto.Socket, in place of any there, and is its
// SocketID.
func listenSocket() (*net.UnixListener, SocketID, error) {
	listener, id, err := bindSocket()
	if err != nil {
		return nil, SocketID{}, fmt.Errorf("control socket %s: %w", proto.Socket, err)
	}
	return listener, id, nil
}

func bindSocket() (*net.UnixListener, SocketID, error) {
	if err := os.Remove(proto.Socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, SocketID{}, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: proto.Socket, Net: "unix"})
	if err != nil {
		return nil, SocketID{}, err
	}
	// Removing it is removeSocket's call: a proxy that took over has its own there.
	listener.SetUnlinkOnClose(false)
	if err := os.Chmod(proto.Socket, 0o600); err != nil {
		listener.Close()
		return nil, SocketID{}, err
	}
	id, err := socketID()
	if err != nil {
		listener.Close()
		return nil, SocketID{}, err
	}
	return listener, id, nil
}

// removeSocket leaves the socket when a proxy that took over has bound its own there.
func removeSocket(ours SocketID) {
	id, err := socketID()
	if err != nil || id != ours {
		return
	}
	if err := os.Remove(proto.Socket); err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Warn("remove control socket", "error", err)
	}
}

// Listening is each listener, with its server and proxy.
type Listening struct {
	Servers   []*http.Server
	Proxies   []*Proxy
	listeners []net.Listener
	gated     []*GatedListener
}

func newListening(bound []net.Listener, proxies []*Proxy, certs *CertStore) *Listening {
	listening := &Listening{}
	visitors := newVisitors(maxVisitors, maxVisitorsEach)
	for i, listener := range bound {
		proxy := proxies[i]
		var counted *Visitors
		if proxy.Public {
			counted = visitors
		}
		gated := newGatedListener(listener, proxy.Gate, counted)
		server := newServer(proxy)
		var serving net.Listener = gated
		if proxy.TLS {
			server.TLSConfig = tlsConfig(certs)
			serving = tls.NewListener(gated, server.TLSConfig)
		}
		listening.Servers = append(listening.Servers, server)
		listening.Proxies = append(listening.Proxies, proxy)
		listening.gated = append(listening.gated, gated)
		listening.listeners = append(listening.listeners, serving)
	}
	return listening
}

func (l *Listening) serve() {
	for i, server := range l.Servers {
		listener := l.listeners[i]
		go l.gated[i].accept()
		go func() { _ = server.Serve(listener) }()
	}
}

// newServer: other nodes' proxies speak HTTP/1; visitors over HTTPS
// speak HTTP/2 too.
func newServer(proxy *Proxy) *http.Server {
	server := &http.Server{
		Handler:                      proxy,
		ReadHeaderTimeout:            headerReadTimeout,
		IdleTimeout:                  headerReadTimeout,
		ErrorLog:                     debugLog(),
		DisableGeneralOptionsHandler: true,
	}
	if proxy.Public {
		server.IdleTimeout = publicIdle
		server.MaxHeaderBytes = maxHeaderBytes
		server.HTTP2 = &http.HTTP2Config{MaxConcurrentStreams: maxStreams}
	}
	return server
}

func tlsConfig(certs *CertStore) *tls.Config {
	return &tls.Config{
		GetCertificate: certs.Get,
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1"},
	}
}

// GatedListener hands its server only connections from peers its gate admits. A peer its
// listener doesn't admit, such as another project's container, is closed unanswered: it must
// not reach a service by its Host, past Cloudflare and with headers of its own making.
type GatedListener struct {
	inner net.Listener
	// Who this listener serves at all: other nodes' proxies on the peer listener, anyone on the
	// public ones.
	gate Gate
	// Counts the visitors' connections; nil on the peer listener.
	visitors *Visitors
	conns    chan net.Conn
	done     chan struct{}
	closing  sync.Once
}

func newGatedListener(inner net.Listener, gate Gate, visitors *Visitors) *GatedListener {
	return &GatedListener{
		inner:    inner,
		gate:     gate,
		visitors: visitors,
		conns:    make(chan net.Conn),
		done:     make(chan struct{}),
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
	if !l.gate.Admits(peer) {
		slog.Debug("closed a connection from a peer this listener doesn't serve", "peer", conn.RemoteAddr().String())
		conn.Close()
		return
	}
	if tcp, ok := conn.(*net.TCPConn); ok && l.visitors != nil {
		counted, ok := l.visitors.Enter(peer, tcp)
		if !ok {
			conn.Close()
			return
		}
		conn = counted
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
