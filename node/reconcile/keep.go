package reconcile

import (
	"log/slog"
	"net/netip"
	"slices"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

func (n *node) UpgradeProxy() error {
	upgrade, err := n.Proxy().Outdated(n.Shutdown)
	if err != nil {
		return passProxyUpgrade(err)
	}
	if upgrade == nil {
		return nil
	}
	if upgrade.Beside {
		upgraded := n.Proxy().Upgrade(upgrade, n.Shutdown)
		if err := n.CheckCancelled(); err != nil {
			return err
		}
		return passProxyUpgrade(upgraded)
	}
	connectors, err := tunnelOurs(n.Engine)
	if err != nil {
		return passProxyUpgrade(err)
	}
	for _, connector := range connectors {
		if connector.State != docker.StateRunning && connector.State != docker.StateRestarting {
			continue
		}
		if !slices.Contains(n.State.Paused, connector.ID) {
			n.State.Paused = append(n.State.Paused, connector.ID)
		}
	}
	if err := n.Store.Save(&n.State); err != nil {
		return err
	}
	var upgraded error
	if _, err := tunnelPause(n.Engine); err != nil {
		upgraded = err
	} else {
		upgraded = n.Proxy().Upgrade(upgrade, n.Shutdown)
	}
	if err := n.CheckCancelled(); err != nil {
		return err
	}
	answers, err := n.keepProxy()
	if err != nil {
		return err
	}
	if answers {
		n.resumePaused()
	}
	if err := n.Store.Save(&n.State); err != nil {
		return err
	}
	return passProxyUpgrade(upgraded)
}

func (n *node) KeepServing() error {
	offline := n.Offline
	var serves *bool
	if offline != nil {
		if err := n.logged(n.ServeNetwork(offline.Subnet)); err != nil {
			return err
		}
		if err := n.logged(n.Guard()); err != nil {
			return err
		}
		n.Revive(nil)
		serving := n.Serving()
		serves = n.Serves(serving)
		n.Refresh(offline, serving)
	}
	answers, err := n.keepProxy()
	if err != nil {
		return err
	}
	if offline != nil {
		if err := n.PushRoutes(offline); err != nil {
			return err
		}
	}
	if answers && (serves == nil || *serves) {
		n.resumePaused()
	}
	// Back in the tunnel only behind a proxy that answers.
	var holding *bool
	if serves != nil && (!*serves || answers) {
		holding = serves
	}
	if err := n.logged(n.holdTunnel(holding)); err != nil {
		return err
	}
	return n.logged(n.Store.Save(&n.State))
}

func (n *node) logged(step error) error {
	if step == nil {
		return nil
	}
	if err := n.CheckCancelled(); err != nil {
		return err
	}
	slog.Warn(step.Error())
	return nil
}

func (n *node) keepProxy() (bool, error) {
	connectors, err := tunnelOurs(n.Engine)
	if err != nil {
		slog.Warn("tunnel: " + err.Error())
		return false, nil
	}
	if len(connectors) == 0 && len(n.State.Units) == 0 {
		return false, nil
	}
	if err := n.Proxy().Ensure(n.Shutdown); err != nil {
		if err := n.CheckCancelled(); err != nil {
			return false, err
		}
		slog.Warn("proxy: " + err.Error())
		return false, nil
	}
	return true, nil
}

// resumePaused starts only those: a connector Meridian meant to remove stays stopped.
func (n *node) resumePaused() {
	if len(n.State.Paused) == 0 {
		return
	}
	tunnelResume(n.Engine, n.State.Paused)
	connectors, err := tunnelOurs(n.Engine)
	if err != nil {
		slog.Warn("tunnel: " + err.Error())
		return
	}
	n.State.Paused = slices.DeleteFunc(n.State.Paused, func(id string) bool {
		for _, connector := range connectors {
			if connector.ID == id && (connector.State == docker.StateCreated || connector.State == docker.StateExited) {
				return false
			}
		}
		return true
	})
}

// Tunnel brings the proxy up first: a new node's requests then reach copies on other nodes while
// its own pull.
func (n *node) Tunnel(desired *proto.Desired, offline *offlineState, serves *bool) error {
	if desired.Tunnel != nil {
		if err := n.Proxy().Ensure(n.Shutdown); err != nil {
			if err := n.CheckCancelled(); err != nil {
				return err
			}
			slog.Warn("tunnel: " + err.Error())
			return nil
		}
		if err := n.PushRoutes(offline); err != nil {
			return err
		}
		if serves != nil && !*serves {
			return n.holdTunnel(serves)
		}
	}
	if len(n.State.Paused) > 0 || len(n.State.Held) > 0 {
		n.State.Paused = nil
		n.State.Held = nil
		if err := n.Store.Save(&n.State); err != nil {
			return err
		}
	}
	var dns *netip.Addr
	if n.Gateway != nil {
		gateway := *n.Gateway
		dns = &gateway
	}
	if err := tunnelApply(n.Engine, desired.Tunnel, dns, &n.TunnelUnwanted, n.Shutdown); err != nil {
		if err := n.CheckCancelled(); err != nil {
			return err
		}
		slog.Warn("tunnel: " + err.Error())
	}
	return nil
}

// Serves is true with no units (the proxy forwards to other nodes) or with one running; nil when
// Docker can't say.
func (n *node) Serves(serving *servingContainers) *bool {
	if serving == nil {
		return nil
	}
	serves := len(n.State.Units) == 0
	for _, record := range n.State.Units {
		if _, ok := serving.Get(record.App); ok {
			serves = true
			break
		}
	}
	return &serves
}

// holdTunnel keeps the node out of the tunnel while it holds units but runs none, so Cloudflare
// sends visitors elsewhere.
func (n *node) holdTunnel(serves *bool) error {
	switch {
	case serves != nil && !*serves:
		held := n.State.Paused
		n.State.Paused = nil
		stopped, err := tunnelPause(n.Engine)
		if err != nil {
			slog.Warn("tunnel: " + err.Error())
		} else if len(stopped) > 0 {
			slog.Warn("no unit of this server runs: out of the tunnel until one does")
			held = append(held, stopped...)
		}
		if len(held) == 0 {
			return nil
		}
		for _, id := range held {
			if !slices.Contains(n.State.Held, id) {
				n.State.Held = append(n.State.Held, id)
			}
		}
	case serves != nil && *serves && len(n.State.Held) > 0:
		held := n.State.Held
		n.State.Held = nil
		tunnelResume(n.Engine, held)
	default:
		return nil
	}
	return n.Store.Save(&n.State)
}
