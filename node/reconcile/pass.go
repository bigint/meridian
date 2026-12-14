// Steps run in dependency order; until the control socket brings a state the node keeps serving its
// last saved one.

package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/node/client"
	"github.com/bigint/meridian/node/dns"
	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/network"
	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

const reconcileRequestTimeout = 30 * time.Second

// A pass's own failures; others come wrapped by what failed.
var (
	errPassUnlisted = errors.New("the firewall waits until Docker lists this server's containers")
	// errCancelled is a pass, or a wait in it, that shutdown ended.
	errCancelled = errors.New("interrupted")
)

func passProxyUpgrade(err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("proxy upgrade: %w", err)
}

type firewallApplied struct {
	DNS bool
	At  time.Time
}

type volumesMeasured struct {
	At time.Time
	// The units with a volume then, by key and fingerprint.
	Units [][2]string
}

type node struct {
	API        *meridianAPI
	Engine     *docker.Engine
	Firewall   *network.Firewall
	ProxyImage string
	// Meridian's own address, and where it last led.
	MeridianURL      string
	MeridianAt       []netip.AddrPort
	MeridianLookedUp time.Time
	Shutdown         context.Context
	Store            *stateStore
	State            savedState
	Last             *proto.Desired
	// The revision the last whole pass applied.
	Applied          *string
	Offline          *offlineState
	OfflineStore     *stateStore
	ReportsHeld      bool
	FirewallApplied  *firewallApplied
	PeeringApplied   *proto.Peering
	DNS              *dns.Resolver
	Gateway          *netip.Addr
	PrivateInterface *string
	VolumesDropped   map[uuid.UUID]struct{}
	VolumesKept      map[uuid.UUID]string
	// When volumes were last measured, and the units with one then.
	VolumesMeasured *volumesMeasured
	// Measured, not yet sent.
	VolumeSizes []proto.VolumeSize
	SweepAt     time.Time
	// Probes other edges.
	Prober *Prober
	// The desired revision whose certificates the proxy holds, and when they were last looked at.
	CertificatesFor string
	CertificatesAt  time.Time
	// Whether a unit of this node serves, as last looked at, and as Meridian last took it.
	ServesNow    *bool
	ServesSent   *bool
	ServesSentAt time.Time
}

func openNode(config Config, engine *docker.Engine, shutdown context.Context) (*node, error) {
	meridian := proto.NewMeridian(config.Meridian, client.UserAgent(), reconcileRequestTimeout)
	transfer := proto.NewMeridian(config.Meridian, client.UserAgent(), 0)
	offlineStore, offline := storeLoadDisposable[*offlineState](stateFile + ".offline")
	store, state, err := storeLoad[savedState](stateFile)
	if err != nil {
		return nil, err
	}
	state.ensure()
	return &node{
		API:              &meridianAPI{Meridian: meridian, Transfer: transfer},
		Engine:           engine,
		Firewall:         network.NewFirewall(shutdown),
		DNS:              dns.NewResolver(config.NodeImage, shutdown),
		PrivateInterface: config.PrivateInterface,
		VolumesDropped:   map[uuid.UUID]struct{}{},
		VolumesKept:      map[uuid.UUID]string{},
		SweepAt:          time.Now().Add(sweepFirst),
		Prober:           NewProber(),
		ProxyImage:       config.ProxyImage,
		MeridianURL:      meridianURL(config.Meridian),
		Shutdown:         shutdown,
		Store:            store,
		State:            state,
		Offline:          offline,
		OfflineStore:     offlineStore,
	}, nil
}

func (n *node) Proxy() proxyHandle {
	return proxyHandle{
		Engine:  n.Engine,
		Image:   n.ProxyImage,
		Offline: n.Offline,
		Address: proxyAddress(n.Offline),
	}
}

// proxyAddress is where the proxy goes on the private network; nil before its subnet is known.
func proxyAddress(o *offlineState) *netip.Addr {
	if o == nil || o.Subnet == nil {
		return nil
	}
	address, ok := docker.LastHost(*o.Subnet)
	if !ok {
		return nil
	}
	return &address
}

// Start serves the saved state before the control socket brings any, which may take a while if
// Meridian is unreachable.
func (n *node) Start() {
	if n.KeepServing() != nil {
		return
	}
	if err := n.UpgradeProxy(); err != nil {
		slog.Warn(err.Error())
	}
	if n.Gateway != nil {
		n.DNS.Upgrade(n.Engine)
	}
}

func (n *node) Pass(latest *proto.Desired) error {
	n.ReportsHeld = false
	if err := n.Flush(); err != nil {
		return err
	}

	if latest == nil {
		return n.KeepServing()
	}
	proxyMoved, err := n.take(latest)
	if err != nil {
		return err
	}
	desired, offline := n.Last, n.Offline
	n.Prober.Set(desired.ProbeTargets)
	// Only a state not yet applied whole looks for orphans.
	fresh := n.Applied == nil || *n.Applied != desired.Revision

	if err := n.ApplyNetwork(offline.Subnet); err != nil {
		return err
	}
	// A proxy made before its address was known moves to it.
	if proxyMoved {
		if err := n.UpgradeProxy(); err != nil {
			if err := n.CheckCancelled(); err != nil {
				return err
			}
			slog.Warn(err.Error())
		}
	}
	offVersion := n.Revive(desired.Units)
	// Answer names now: after a restart the DNS knows none yet.
	serving := n.Serving()
	serves := n.Serves(serving)
	if serves != nil {
		n.ServesNow = serves
	}
	n.Refresh(offline, serving)
	n.SyncCertificates(desired)
	if err := n.EnsureProxy(desired, offline); err != nil {
		return err
	}
	n.RestoresOver(desired)
	if err := n.Exports(desired); err != nil {
		return err
	}

	units := make([]*proto.Unit, 0, len(desired.Units))
	for i := range desired.Units {
		units = append(units, &desired.Units[i])
	}
	slices.SortStableFunc(units, func(a, b *proto.Unit) int {
		return strings.Compare(a.Key, b.Key)
	})
	for _, unit := range units {
		if n.Due(unit, offVersion) {
			if err := n.Apply(unit, offline); err != nil {
				return err
			}
		}
	}
	if err := n.RemoveUnwanted(desired, units, fresh); err != nil {
		return err
	}
	n.DropVolumes(desired)
	n.MeasureVolumes(desired)
	if err := n.CheckCancelled(); err != nil {
		return err
	}

	// Again: a first deploy may have just made the proxy.
	if err := n.PushRoutes(offline); err != nil {
		return err
	}

	serving = n.Serving()
	n.Refresh(offline, serving)

	n.Applied = new(desired.Revision)
	if err := n.Store.Save(&n.State); err != nil {
		return err
	}
	n.Sweep()
	return n.Flush()
}

// take takes a state not seen before; true if the proxy's address moved with it.
func (n *node) take(desired *proto.Desired) (bool, error) {
	if n.Last != nil && n.Last.Revision == desired.Revision {
		return false, nil
	}
	slog.Info("desired state", "revision", desired.Revision, "units", len(desired.Units))
	n.JoinedAs(desired.Server)
	offline := offlineFrom(desired, n.MeridianURL)
	proxyMoved := !proto.SamePtr(proxyAddress(n.Offline), proxyAddress(offline))
	if err := n.OfflineStore.Save(offline); err != nil {
		return false, err
	}
	n.Offline = offline
	n.Last = desired
	return proxyMoved, nil
}

func (n *node) CheckCancelled() error {
	if n.Shutdown.Err() != nil {
		return errCancelled
	}
	return nil
}

func meridianURL(config proto.Config) string {
	if config.URL == nil {
		return ""
	}
	return strings.TrimSuffix(config.URL.String(), "/")
}
