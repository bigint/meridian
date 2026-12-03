// Command torii is the Meridian reverse proxy and its control CLI.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/acme"

	"github.com/bigint/meridian/torii/internal/accesslog"
	"github.com/bigint/meridian/torii/internal/control"
	"github.com/bigint/meridian/torii/internal/router"
	"github.com/bigint/meridian/torii/internal/state"
	"github.com/bigint/meridian/torii/internal/tlsconf"
)

var version = "dev"

const (
	defaultSocket = "/run/torii/torii.sock"
	defaultState  = "/var/lib/torii/state.json"
	defaultCerts  = "/var/lib/torii/certs"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "torii:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: torii run|deploy|remove|list|remote|version")
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version":
		fmt.Fprintln(stdout, version)
		return nil
	case "run":
		return runServer(rest)
	case "deploy":
		return runDeploy(rest)
	case "remove":
		return runRemove(rest)
	case "list":
		return runList(rest, stdout)
	case "remote":
		return runRemote(rest, stdout)
	default:
		return fmt.Errorf("unknown command %q", cmd)
	}
}

// multi is a repeatable string flag.
type multi []string

func (m *multi) String() string     { return strings.Join(*m, ",") }
func (m *multi) Set(v string) error { *m = append(*m, v); return nil }

// parseFlags parses fs over args allowing flags before and after the
// positional arguments, which it returns.
func parseFlags(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		if fs.NArg() == 0 {
			return pos, nil
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
}

func newFlagSet(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("torii "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func parseDeploy(args []string) (string, control.DeployRequest, time.Duration, error) {
	fs := newFlagSet("deploy")
	var req control.DeployRequest
	var hosts, headers multi
	var wait time.Duration
	fs.StringVar(&req.Target, "target", "", "")
	fs.Var(&hosts, "host", "")
	fs.BoolVar(&req.TLS, "tls", false, "")
	fs.StringVar(&req.HealthPath, "health-path", "", "")
	fs.StringVar(&req.HealthTimeout, "health-timeout", "", "")
	fs.StringVar(&req.DrainTimeout, "drain-timeout", "", "")
	fs.Var(&headers, "log-request-header", "")
	fs.DurationVar(&wait, "wait", 0, "")
	pos, err := parseFlags(fs, args)
	if err != nil {
		return "", req, 0, err
	}
	if len(pos) != 1 {
		return "", req, 0, errors.New("usage: torii deploy <service> --target <addr> --host <host>... [--tls] [--wait <duration>]")
	}
	if wait < 0 {
		return "", req, 0, fmt.Errorf("invalid --wait %s: must not be negative", wait)
	}
	req.Hosts, req.LogRequestHeaders = hosts, headers
	return pos[0], req, wait, nil
}

// signalContext is cancelled on SIGINT or SIGTERM.
func signalContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
}

func runDeploy(args []string) error {
	name, req, wait, err := parseDeploy(args)
	if err != nil {
		return err
	}
	ctx, stop := signalContext()
	defer stop()
	return deployWithin(ctx, control.Dial(socketFromEnv()), name, req, wait)
}

// deployWithin runs the deploy, bounded by wait when it is positive. The
// bound covers queueing behind other changes as well as the health check;
// when it passes the request is cancelled, and Torii does not switch a
// service for a request that has gone.
func deployWithin(ctx context.Context, c *control.Client, name string, req control.DeployRequest, wait time.Duration) error {
	if wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	err := c.Deploy(ctx, name, req)
	if err != nil && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		// The deadline may pass after the swap, while the old target drains,
		// so look before saying which way it went.
		lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		svcs, lerr := c.List(lctx)
		if lerr != nil {
			return fmt.Errorf("deploy %s timed out after %s (--wait); outcome unknown: %v", name, wait, lerr)
		}
		for _, s := range svcs {
			if s.Name == name && s.Target == req.Target {
				return fmt.Errorf("deploy %s timed out after %s (--wait) while draining; switched to %s", name, wait, req.Target)
			}
		}
		return fmt.Errorf("deploy %s timed out after %s (--wait); not switched to %s", name, wait, req.Target)
	}
	return err
}

func runRemove(args []string) error {
	fs := newFlagSet("remove")
	pos, err := parseFlags(fs, args)
	if err != nil || len(pos) != 1 {
		return errors.New("usage: torii remove <service>")
	}
	ctx, stop := signalContext()
	defer stop()
	return control.Dial(socketFromEnv()).Remove(ctx, pos[0])
}

func runList(args []string, stdout io.Writer) error {
	fs := newFlagSet("list")
	pos, err := parseFlags(fs, args)
	if err != nil || len(pos) != 0 {
		return errors.New("usage: torii list")
	}
	ctx, stop := signalContext()
	defer stop()
	svcs, err := control.Dial(socketFromEnv()).List(ctx)
	if err != nil {
		return err
	}
	for _, s := range svcs {
		tlsMark := ""
		if s.TLS {
			tlsMark = " tls"
		}
		fmt.Fprintf(stdout, "%s\t%s\t%s%s\n", s.Name, s.Target, strings.Join(s.Hosts, ","), tlsMark)
	}
	return nil
}

// socketFromEnv is the control socket the client commands use.
func socketFromEnv() string {
	if v := os.Getenv("TORII_SOCKET"); v != "" {
		return v
	}
	return defaultSocket
}

// loadFallback reads the certificate Torii serves to a hello with no name or
// a host it doesn't issue for: nil without the flags.
func loadFallback(certPath, keyPath string) (*tls.Certificate, error) {
	switch {
	case certPath == "" && keyPath == "":
		return nil, nil
	case certPath == "" || keyPath == "":
		return nil, errors.New("--fallback-cert and --fallback-key go together")
	}
	c, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("fallback certificate: %w", err)
	}
	return &c, nil
}

func runServer(args []string) error {
	fs := newFlagSet("run")
	httpAddr := fs.String("http", ":80", "")
	httpsAddr := fs.String("https", ":443", "")
	// The tunnel listener is for the node's Cloudflare Tunnel connector, on
	// the meridian network; it is never published on the host. A host it
	// doesn't serve goes on to the node that does, at its mesh listener,
	// which serves only this node's own services, so nothing goes round.
	tunnelAddr := fs.String("tunnel", ":8080", "")
	meshAddr := fs.String("mesh", ":8081", "")
	socket := fs.String("socket", defaultSocket, "")
	statePath := fs.String("state", defaultState, "")
	certs := fs.String("certs", defaultCerts, "")
	fallbackCert := fs.String("fallback-cert", "", "")
	fallbackKey := fs.String("fallback-key", "", "")
	pos, err := parseFlags(fs, args)
	if err != nil || len(pos) != 0 {
		return errors.New("usage: torii run [--http :80] [--https :443] [--tunnel :8080] [--mesh :8081] [--socket path] [--state path] [--fallback-cert path --fallback-key path]")
	}
	fallback, err := loadFallback(*fallbackCert, *fallbackKey)
	if err != nil {
		return err
	}

	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))

	table := router.NewTable()
	svcs, err := state.Load(*statePath)
	if err != nil {
		return fmt.Errorf("load state: %w", err)
	}
	control.Restore(table, svcs)
	remotePath := filepath.Join(filepath.Dir(*statePath), "remote.json")
	routes, err := state.LoadRemote(remotePath)
	if err != nil {
		return fmt.Errorf("load remote routes: %w", err)
	}
	remote := router.NewRemote()
	remote.Set(routes)

	access := accesslog.New(os.Stdout)
	proxy := router.NewProxy(table, nil, access)
	manager := tlsconf.Manager(table, *certs)

	ln, err := listenSocket(*socket)
	if err != nil {
		return err
	}

	timeouts := func(h http.Handler, addr string) *http.Server {
		return &http.Server{Addr: addr, Handler: h, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	}
	httpSrv := timeouts(manager.HTTPHandler(tlsconf.Redirect(table, proxy)), *httpAddr)
	httpsSrv := timeouts(proxy, *httpsAddr)
	tunnelSrv := timeouts(router.Trusted(router.NewProxy(table, remote, access)), *tunnelAddr)
	meshSrv := timeouts(router.Trusted(proxy), *meshAddr)
	httpsSrv.TLSConfig = &tls.Config{
		GetCertificate: tlsconf.Certificates(table, manager.GetCertificate, fallback),
		NextProtos:     []string{"h2", "http/1.1", acme.ALPNProto},
	}
	ctlSrv := &http.Server{Handler: control.NewServer(table, *statePath, remote, remotePath), ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signalContext()
	defer stop()

	errc := make(chan error, 5)
	go func() { errc <- ctlSrv.Serve(ln) }()
	go func() { errc <- httpSrv.ListenAndServe() }()
	go func() { errc <- tunnelSrv.ListenAndServe() }()
	go func() { errc <- meshSrv.ListenAndServe() }()
	go func() { errc <- httpsSrv.ListenAndServeTLS("", "") }()
	slog.Info("torii started", "version", version, "http", *httpAddr, "https", *httpsAddr, "tunnel", *tunnelAddr, "mesh", *meshAddr, "socket", *socket)

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errc:
	}

	sctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, s := range []*http.Server{httpSrv, httpsSrv, tunnelSrv, meshSrv, ctlSrv} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.Shutdown(sctx); err != nil {
				s.Close()
			}
		}()
	}
	wg.Wait()
	os.Remove(*socket)
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}
	return nil
}

// listenSocket creates the socket's directory, clears a stale socket file
// and listens with mode 0600.
func listenSocket(path string) (net.Listener, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("remove stale socket: %w", err)
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		return nil, err
	}
	return ln, nil
}

// runRemote sets the remote routes, host=addr[,addr]... replacing them all;
// with --list it prints them instead.
func runRemote(args []string, stdout io.Writer) error {
	fs := newFlagSet("remote")
	list := fs.Bool("list", false, "")
	pos, err := parseFlags(fs, args)
	usage := errors.New("usage: torii remote [<host>=<addr>[,<addr>]...] | torii remote --list")
	if err != nil || (*list && len(pos) != 0) {
		return usage
	}
	ctx, stop := signalContext()
	defer stop()
	c := control.Dial(socketFromEnv())
	if *list {
		routes, err := c.Remote(ctx)
		if err != nil {
			return err
		}
		for _, h := range slices.Sorted(maps.Keys(routes)) {
			fmt.Fprintf(stdout, "%s\t%s\n", h, strings.Join(routes[h], ","))
		}
		return nil
	}
	routes := map[string][]string{}
	for _, p := range pos {
		host, addrs, ok := strings.Cut(p, "=")
		if !ok || host == "" || addrs == "" {
			return usage
		}
		routes[host] = strings.Split(addrs, ",")
	}
	return c.SetRemote(ctx, routes)
}
