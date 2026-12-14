package reconcile

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"net/netip"
	"slices"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/network"
	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// How often the firewall takes up who runs here, between passes too.
const reconcileWatchEvery = 2 * time.Second

// reconcileMembers is each running container's address, with its project.
func reconcileMembers(containers []docker.Summary) map[netip.Addr]uuid.UUID {
	members := map[netip.Addr]uuid.UUID{}
	for _, container := range containers {
		if container.State != docker.StateRunning {
			continue
		}
		address, ok := v4(container.Addresses[network.Network])
		if !ok {
			continue
		}
		// The node sets this label on every container it makes, over any the image carries.
		label, ok := container.Labels[proto.ProjectIDLabel]
		if !ok {
			continue
		}
		project, err := uuid.Parse(label)
		if err != nil {
			continue
		}
		members[address] = project
	}
	return members
}

// reconcileWatch keeps the firewall's rules among containers current while a pass is busy with
// one unit, such as when Docker restarts a container on another address, or another project's
// takes one up.
func reconcileWatch(ctx context.Context, engine *docker.Engine, firewall *network.Firewall) {
	every := time.NewTicker(reconcileWatchEvery)
	defer every.Stop()
	for {
		containers, err := engine.ListLabelled(context.Background(), proto.AppLabel)
		if err == nil {
			if err := firewall.Relist(reconcileMembers(containers)); err != nil {
				slog.Warn("keep the rules among containers current: " + err.Error())
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-every.C:
		}
	}
}

// servingContainers is which containers serve here, as Docker lists them.
type servingContainers struct {
	Newest map[string]netip.Addr
	Every  map[string][]netip.Addr
	// Every running container's address, with its project.
	Members map[netip.Addr]uuid.UUID
}

// Serving is which containers serve here; nil when Docker can't say.
func (n *node) Serving() *servingContainers {
	containers, err := n.Engine.ListLabelled(context.Background(), proto.AppLabel)
	if err != nil {
		slog.Warn("look for the serving containers: " + err.Error())
		return nil
	}
	members := reconcileMembers(containers)
	type newest struct {
		created int64
		address netip.Addr
	}
	newestOf := map[string]newest{}
	every := map[string][]netip.Addr{}
	for _, container := range containers {
		if container.State != docker.StateRunning {
			continue
		}
		app, ok := container.Labels[proto.AppLabel]
		if !ok {
			continue
		}
		address, ok := v4(container.Addresses[network.Network])
		if !ok {
			continue
		}
		every[app] = append(every[app], address)
		if have, ok := newestOf[app]; !ok || have.created < container.Created {
			newestOf[app] = newest{created: container.Created, address: address}
		}
	}
	serving := &servingContainers{Newest: map[string]netip.Addr{}, Every: every, Members: members}
	for app, one := range newestOf {
		serving.Newest[app] = one.address
	}
	return serving
}

// Isolation is who may reach whom among containers, from the containers running here and the last
// state Meridian gave; that state stays in force while Meridian is out of reach.
func (n *node) Isolation(serving *servingContainers) network.Isolation {
	offline := n.Offline
	isolation := network.Isolation{
		Others:    map[string]struct{}{},
		Interface: n.PrivateInterface,
		Servers:   map[netip.Addr]struct{}{},
		Proxies:   map[netip.Addr]struct{}{},
		Peers:     map[netip.Addr]struct{}{},
		Local:     serving.Members,
		Remote:    map[uuid.UUID]map[netip.Addr]struct{}{},
	}
	if offline != nil {
		isolation.Subnet = offline.Subnet
		if proxy := proxyAddress(offline); proxy != nil && offline.Public {
			isolation.Public = &network.Public{Proxy: *proxy, DNS: offline.Nameserver != nil, Meridian: n.MeridianAddrs()}
		}
		for project, names := range offline.Internal {
			addresses := map[netip.Addr]struct{}{}
			for _, list := range names {
				for _, address := range list {
					if address.Is4() {
						addresses[address] = struct{}{}
					}
				}
			}
			isolation.Remote[project] = addresses
		}
		for _, address := range offline.ProxyPeers {
			if address.Is4() {
				isolation.Peers[address] = struct{}{}
			}
		}
		for _, address := range offline.Servers {
			if address.Is4() {
				isolation.Servers[address] = struct{}{}
			}
		}
		for _, subnet := range offline.Subnets {
			isolation.Others[subnet] = struct{}{}
		}
	}
	// Where the proxy is meant to be, and where it is if it was made before that was known.
	if isolation.Subnet != nil {
		if meant, ok := docker.LastHost(*isolation.Subnet); ok {
			isolation.Proxies[meant] = struct{}{}
		}
	}
	if n.State.Proxy != nil {
		if listener, err := netip.ParseAddrPort(*n.State.Proxy); err == nil && listener.Addr().Is4() {
			isolation.Proxies[listener.Addr()] = struct{}{}
		}
	}
	return isolation
}

// Refresh notes where each unit is served from; failed units are reported too: the old container
// still serves.
func (n *node) Refresh(offline *offlineState, serving *servingContainers) {
	if serving == nil {
		return
	}
	for _, key := range slices.Sorted(maps.Keys(n.State.Units)) {
		record := n.State.Units[key]
		var address *string
		if served, ok := serving.Newest[record.App]; ok {
			address = new(served.String())
		}
		if proto.SamePtr(address, record.Address) {
			continue
		}
		record.Address = address
		n.State.Units[key] = record
		if address != nil {
			slog.Info("served from "+*address, "unit", key)
		} else {
			slog.Info("served from nowhere", "unit", key)
		}
		n.Record(key, record.Deployment, record.Outcome.Status, record.Error, address)
	}

	// Before the resolver: a name it newly answers is then already reachable.
	if err := n.Firewall.Isolate(n.Isolation(serving)); err != nil {
		slog.Warn("firewall: " + err.Error())
	}

	if n.Gateway == nil {
		return
	}
	// The resolver answers a container only its own project's names.
	local := map[uuid.UUID]map[string][]netip.Addr{}
	callers := map[netip.Addr]uuid.UUID{}
	for _, service := range sortedUUIDs(offline.Private) {
		private := offline.Private[service]
		names, ok := local[private.Project]
		if !ok {
			names = map[string][]netip.Addr{}
			local[private.Project] = names
		}
		addresses, ok := names[private.Name]
		if !ok {
			addresses = []netip.Addr{}
		}
		app := proto.AppName(service)
		if address, ok := serving.Newest[app]; ok {
			addresses = append(addresses, address)
		}
		names[private.Name] = addresses
		for _, address := range serving.Every[app] {
			callers[address] = private.Project
		}
	}
	n.DNS.Update(local, offline.Internal, callers)
	if proxy := proxyAddress(offline); proxy != nil && offline.Public {
		n.DNS.Public(proxy, offline.Domains)
	} else {
		n.DNS.Public(nil, nil)
	}
}

// v4 is an IPv4 address written as text; false for anything else.
func v4(text string) (netip.Addr, bool) {
	address, err := netip.ParseAddr(text)
	if err != nil || !address.Is4() {
		return netip.Addr{}, false
	}
	return address, true
}

func sortedUUIDs[V any](m map[uuid.UUID]V) []uuid.UUID {
	return slices.SortedFunc(maps.Keys(m), func(a, b uuid.UUID) int {
		return bytes.Compare(a[:], b[:])
	})
}
