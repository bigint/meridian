package reconcile

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/bigint/meridian/node/network"
	"github.com/bigint/meridian/proto"
)

// Reapplied so rules lost to Docker or ufw restarts come back.
const reconcileFirewallReapply = 60 * time.Second

// ApplyNetwork applies the firewall even when the network fails, so isolation rules stay current.
func (n *node) ApplyNetwork(subnet *string) error {
	networked := n.ServeNetwork(subnet)
	if err := n.Guard(); err != nil {
		return err
	}
	return networked
}

func (n *node) Guard() error {
	dns := n.Gateway != nil
	applied := n.FirewallApplied
	if applied != nil && applied.DNS == dns {
		if time.Since(applied.At) >= reconcileFirewallReapply {
			if err := n.writeFirewall(dns); err != nil {
				if err := n.CheckCancelled(); err != nil {
					return err
				}
				slog.Warn("firewall: " + err.Error())
			} else {
				n.FirewallApplied = &firewallApplied{DNS: dns, At: time.Now()}
			}
		}
		return nil
	}
	if err := n.writeFirewall(dns); err != nil {
		return err
	}
	if dns {
		slog.Info("firewall applied, private DNS on " + network.Network)
	} else {
		slog.Info("firewall applied")
	}
	n.FirewallApplied = &firewallApplied{DNS: dns, At: time.Now()}
	return nil
}

// writeFirewall needs this server's containers: rules written without them would cut each off from
// its project.
func (n *node) writeFirewall(dns bool) error {
	serving := n.Serving()
	if serving == nil {
		return errPassUnlisted
	}
	isolation := n.Isolation(serving)
	filtered, err := n.Firewall.Apply(dns, isolation)
	if err != nil {
		return fmt.Errorf("firewall: %w", err)
	}
	if !filtered {
		slog.Warn("projects are kept apart between servers only: this server's kernel doesn't show iptables what passes between its own containers; load br_netfilter and set net.bridge.bridge-nf-call-iptables=1, which running the installer again does")
	}
	return nil
}

func (n *node) ServeNetwork(subnet *string) error {
	if subnet == nil {
		n.Gateway = nil
		n.DNS.Stop(n.Engine)
		return nil
	}
	gateway, err := n.Engine.EnsureNetwork(context.Background(), network.Network, *subnet)
	if err != nil {
		return fmt.Errorf("network %s: %w", network.Network, err)
	}
	if !gateway.IsValid() {
		n.Gateway = nil
		slog.Warn(fmt.Sprintf("network %s has no IPv4 gateway: no private DNS", network.Network))
		n.DNS.Stop(n.Engine)
		return nil
	}
	n.Gateway = &gateway
	n.DNS.Serve(n.Engine, gateway, *subnet)
	return nil
}

func (n *node) PushRoutes(offline *offlineState) error {
	if err := n.applyRoutes(offline.Peering()); err != nil {
		if err := n.CheckCancelled(); err != nil {
			return err
		}
		slog.Warn("routes: " + err.Error())
	}
	return nil
}

func (n *node) applyRoutes(peering proto.Peering) error {
	ip, err := n.Proxy().Listener()
	if err != nil || ip == "" {
		return err
	}
	listener := ip + ":" + strconv.Itoa(proto.ProxyPeerPort)
	if n.State.Proxy == nil || *n.State.Proxy != listener {
		n.State.Proxy = &listener
		n.State.ProxySent = false
	}
	if n.PeeringApplied == nil || !samePeering(*n.PeeringApplied, peering) {
		if err := n.Proxy().SetPeering(peering); err != nil {
			return err
		}
		message := fmt.Sprintf("the proxy routes %d domain(s) to other nodes and takes requests from %d address(es) of theirs", len(peering.Routes), len(peering.Peers))
		if peering.Region != nil {
			slog.Info(message, "region", *peering.Region)
		} else {
			slog.Info(message)
		}
		n.PeeringApplied = &peering
	}
	return nil
}

func samePeering(a, b proto.Peering) bool {
	return maps.EqualFunc(a.Routes, b.Routes, slices.Equal) &&
		slices.Equal(a.Peers, b.Peers) &&
		proto.SamePtr(a.Region, b.Region) &&
		a.Name == b.Name &&
		a.Server == b.Server &&
		a.Meridian == b.Meridian &&
		a.Public == b.Public &&
		proto.SameJSON(a.Nameserver, b.Nameserver)
}
