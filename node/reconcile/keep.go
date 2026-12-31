package reconcile

import (
	"log/slog"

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
	upgraded := n.Proxy().Upgrade(upgrade, n.Shutdown)
	// Set again once the proxy settles: it may have failed to save the one it was made with.
	n.PeeringApplied = nil
	if err := n.CheckCancelled(); err != nil {
		return err
	}
	if !upgrade.Beside {
		if err := n.keepProxy(); err != nil {
			return err
		}
	}
	return passProxyUpgrade(upgraded)
}

func (n *node) KeepServing() error {
	offline := n.Offline
	if offline != nil {
		if err := n.logged(n.ServeNetwork(offline.Subnet)); err != nil {
			return err
		}
		if err := n.logged(n.Guard()); err != nil {
			return err
		}
		n.Revive(nil)
		n.Refresh(offline, n.Serving())
	}
	if err := n.keepProxy(); err != nil {
		return err
	}
	if offline != nil {
		if err := n.PushRoutes(offline); err != nil {
			return err
		}
	}
	_ = n.save()
	return nil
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

// keepProxy keeps the proxy up while the node runs units, or takes visitors.
func (n *node) keepProxy() error {
	// An edge takes visitors, and a nameserver answers DNS, even with no unit of its own.
	public := n.Offline != nil && n.Offline.Public
	if len(n.State.Units) == 0 && !public {
		return nil
	}
	if err := n.Proxy().Ensure(n.Shutdown); err != nil {
		if err := n.CheckCancelled(); err != nil {
			return err
		}
		slog.Warn("proxy: " + err.Error())
	}
	return nil
}

// EnsureProxy brings up a public edge's proxy, which takes visitors even before any unit of its own
// runs: they reach copies on other nodes meanwhile.
func (n *node) EnsureProxy(desired *proto.Desired, offline *offlineState) error {
	if !desired.Public {
		return nil
	}
	if err := n.Proxy().Ensure(n.Shutdown); err != nil {
		if err := n.CheckCancelled(); err != nil {
			return err
		}
		slog.Warn("proxy: " + err.Error())
		return nil
	}
	return n.PushRoutes(offline)
}

// Serves is true with no units (the proxy forwards to other nodes) or with one running; nil when
// Docker can't say.
func (n *node) Serves(serving *servingContainers) *bool {
	if serving == nil {
		return nil
	}
	serves := len(n.State.Units) == 0
	for _, record := range n.State.Units {
		if _, ok := serving.Newest[record.App]; ok {
			serves = true
			break
		}
	}
	return &serves
}
