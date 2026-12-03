package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/bigint/meridian/kaji/docker"
	"github.com/bigint/meridian/kaji/internal/node"
	"github.com/bigint/meridian/kaji/mesh"
	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/kaji/pin"
)

const (
	defaultDockerHost = "unix:///var/run/docker.sock"
	defaultNodeState  = "/var/lib/kaji-node/state.json"
	defaultMeshKey    = "/var/lib/kaji-node/wg.key"
	hostnameFile      = "/host/etc/hostname"
)

func cmdNode(ctx context.Context, args []string, stderr io.Writer, getenv func(string) string) error {
	fs := flag.NewFlagSet("node", flag.ContinueOnError)
	interval := fs.Duration("interval", 5*time.Second, "how often to poll Meridian")
	pos, err := parse(fs, args, stderr)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usagef("unexpected argument %q", pos[0])
	}
	if *interval <= 0 {
		return usagef("--interval must be positive (got %s)", *interval)
	}
	base, token := getenv("MERIDIAN_URL"), getenv("MERIDIAN_TOKEN")
	if base == "" {
		return usagef("MERIDIAN_URL is required")
	}
	if token == "" {
		return usagef("MERIDIAN_TOKEN is required")
	}
	meridianPin := strings.TrimSpace(getenv("MERIDIAN_PIN"))
	if meridianPin != "" {
		if err := pin.Valid(meridianPin); err != nil {
			return usagef("%v", err)
		}
	}
	if plainHTTP(base) {
		fmt.Fprintln(stderr, "kaji node: MERIDIAN_URL is plain http: the token and every report cross the network unencrypted. Use https://, or keep Meridian on a network you trust, such as a VPN or tailnet")
	}
	dial, err := dockerDialer(orDefault(getenv("DOCKER_HOST"), defaultDockerHost))
	if err != nil {
		return usagef("%v", err)
	}
	statePath := orDefault(getenv("KAJI_NODE_STATE"), defaultNodeState)
	if err := os.MkdirAll(dirOf(statePath), 0o700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}
	node.Version = version
	c := docker.New(dial)
	defer c.Close()
	n := &node.Node{
		Source:           node.NewHTTPSource(base, token, pinnedClient(meridianPin)),
		Docker:           c,
		Hostname:         hostname(),
		ToriiImage:       toriiImageFor(getenv),
		CloudflaredImage: getenv("KAJI_CLOUDFLARED_IMAGE"),
		StatePath:        statePath,
		Out:              stderr,
	}
	// The mesh needs the host's network, NET_ADMIN and /dev/net/tun: the
	// installer runs kaji node with --network host --cap-add NET_ADMIN
	// --device /dev/net/tun.
	keyPath := orDefault(getenv("KAJI_MESH_KEY"), defaultMeshKey)
	n.Mesh = func(ctx context.Context, m nodeapi.Mesh) error { return mesh.Apply(ctx, m, keyPath) }
	fmt.Fprintf(stderr, "kaji node: %s starting, polling %s every %s\n", version, base, *interval)
	return n.Run(ctx, *interval)
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}

func dirOf(p string) string {
	if i := strings.LastIndex(p, "/"); i > 0 {
		return p[:i]
	}
	return "."
}

// hostname is the host's own name: the mounted /host/etc/hostname when
// kaji runs in a container, else the OS's.
func hostname() string {
	if b, err := os.ReadFile(hostnameFile); err == nil {
		if h := strings.TrimSpace(string(b)); h != "" {
			return h
		}
	}
	h, err := os.Hostname()
	if err != nil || h == "" {
		return "unknown"
	}
	return h
}

// dockerDialer dials the Docker daemon named by a DOCKER_HOST value.
func dockerDialer(host string) (func(context.Context) (net.Conn, error), error) {
	network, addr := "", ""
	switch {
	case strings.HasPrefix(host, "unix://"):
		network, addr = "unix", strings.TrimPrefix(host, "unix://")
	case strings.HasPrefix(host, "tcp://"):
		network, addr = "tcp", strings.TrimPrefix(host, "tcp://")
	default:
		return nil, fmt.Errorf("DOCKER_HOST must start with unix:// or tcp:// (got %q)", host)
	}
	if addr == "" {
		return nil, fmt.Errorf("DOCKER_HOST %q has no address", host)
	}
	return func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}, nil
}

// plainHTTP reports whether raw is an http URL to a host other than
// loopback, where the token would cross the network in the clear.
func plainHTTP(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return false
	}
	h := u.Hostname()
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return false
	}
	ip := net.ParseIP(h)
	return ip == nil || !ip.IsLoopback()
}

// pinnedClient is the client for Meridian: system roots, or only the key
// MERIDIAN_PIN names.
func pinnedClient(meridianPin string) *http.Client {
	c := pin.Client(meridianPin)
	c.Timeout = 30 * time.Second
	return c
}
