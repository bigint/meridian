package node

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/kaji/docker"
	"github.com/bigint/meridian/kaji/internal/deploy"
	"github.com/bigint/meridian/kaji/nodeapi"
)

// toriiName is Torii's container, as deploy makes it.
const toriiName = "torii"

// DefaultCloudflaredImage is the tunnel connector run without
// KAJI_CLOUDFLARED_IMAGE.
const DefaultCloudflaredImage = "cloudflare/cloudflared:2026.11.2"

// tunnelName is the connector's container.
const tunnelName = "cloudflared"

// tunnelHashLabel holds a hash of the image and token the connector was made
// with, so a new token or image replaces it. Only a container carrying it is
// Kaji's to remove.
const tunnelHashLabel = "meridian.tunnel.hash"

const tunnelPullTimeout = 10 * time.Minute

func (n *Node) cloudflaredImage() string {
	if n.CloudflaredImage != "" {
		return n.CloudflaredImage
	}
	return DefaultCloudflaredImage
}

// tunnelCmd runs the connector over HTTP/2. QUIC needs UDP 7844 to the
// edge, which many networks drop, and cloudflared keeps retrying QUIC
// rather than falling back; HTTP/2 goes over TCP.
var tunnelCmd = []string{"tunnel", "--no-autoupdate", "--protocol", "http2", "run"}

func tunnelHash(image, token string) string {
	sum := sha256.Sum256([]byte(image + "\x00" + strings.Join(tunnelCmd, " ") + "\x00" + token))
	return hex.EncodeToString(sum[:16])
}

// applyTunnel runs a connector of the shared Cloudflare Tunnel on the
// meridian network, beside Torii, or removes it when Meridian gives no
// tunnel. Cloudflare holds the tunnel's configuration, which sends every
// request to Torii's tunnel listener; Torii is made first when missing.
func (n *Node) applyTunnel(ctx context.Context, t *nodeapi.Tunnel) error {
	c, err := n.Docker.Inspect(ctx, tunnelName)
	exists := err == nil
	if err != nil && !errors.Is(err, docker.ErrNotFound) {
		return err
	}
	if t == nil {
		if !exists || c.Labels[tunnelHashLabel] == "" {
			return nil
		}
		if err := n.dropTunnel(ctx, c); err != nil {
			return err
		}
		n.logf("tunnel connector removed")
		return nil
	}
	if n.ToriiImage != "" {
		if err := deploy.EnsureTorii(ctx, n.Docker, n.ToriiImage, n.out()); err != nil {
			return fmt.Errorf("torii: %w", err)
		}
	}
	image := n.cloudflaredImage()
	want := tunnelHash(image, t.Token)
	if exists && c.Labels[tunnelHashLabel] == want {
		if c.State == "created" || c.State == "exited" {
			return n.Docker.Start(ctx, c.ID)
		}
		return nil
	}
	pctx, cancel := context.WithTimeout(ctx, tunnelPullTimeout)
	err = n.Docker.Pull(pctx, image, nil)
	cancel()
	if err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	if exists {
		if c.Labels[tunnelHashLabel] == "" {
			return fmt.Errorf("a container named %s that Kaji didn't make is in the way", tunnelName)
		}
		if err := n.dropTunnel(ctx, c); err != nil {
			return err
		}
	}
	if err := n.Docker.EnsureNetwork(ctx, network, ""); err != nil {
		return err
	}
	id, err := n.Docker.Create(ctx, tunnelName, docker.ContainerSpec{
		Image:   image,
		Cmd:     tunnelCmd,
		Env:     []string{"TUNNEL_TOKEN=" + t.Token},
		Labels:  map[string]string{tunnelHashLabel: want},
		Network: network,
		Restart: "always",
	})
	if err != nil {
		return err
	}
	if err := n.Docker.Start(ctx, id); err != nil {
		return err
	}
	n.logf("tunnel connector started (%s)", image)
	return nil
}

func (n *Node) dropTunnel(ctx context.Context, c docker.Container) error {
	if c.State == "running" || c.State == "restarting" {
		if err := n.Docker.Stop(ctx, c.ID, 10*time.Second); err != nil {
			return err
		}
	}
	return n.Docker.Remove(ctx, c.ID)
}

// applyRoutes gives Torii the remote routes when they changed, and notes
// Torii's mesh listener for the next report. A node without Torii yet has
// nothing to give them to: its first deploy makes one.
func (n *Node) applyRoutes(ctx context.Context, routes map[string][]string) error {
	c, err := n.Docker.Inspect(ctx, toriiName)
	if errors.Is(err, docker.ErrNotFound) || (err == nil && c.State != "running") {
		return nil
	} else if err != nil {
		return err
	}
	if ip := c.Addresses[network]; ip != "" {
		addr := net.JoinHostPort(ip, strconv.Itoa(nodeapi.ToriiMeshPort))
		if addr != n.st.Torii {
			n.st.Torii, n.st.ToriiSent = addr, false
		}
	}
	if routes == nil {
		routes = map[string][]string{}
	}
	if n.routesApplied != nil && maps.EqualFunc(n.routesApplied, routes, slices.Equal) {
		return nil
	}
	cmd := []string{"torii", "remote"}
	for _, host := range slices.Sorted(maps.Keys(routes)) {
		cmd = append(cmd, host+"="+strings.Join(routes[host], ","))
	}
	code, out, err := n.Docker.Exec(ctx, toriiName, cmd)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("torii remote: exit %d: %s", code, strings.TrimSpace(out))
	}
	n.routesApplied = routes
	n.logf("torii routes %d domain(s) to other nodes", len(routes))
	return nil
}
