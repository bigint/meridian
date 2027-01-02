package desired

import (
	"context"
	"log/slog"
	"maps"
	"math"
	"net/netip"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/builds"
	"github.com/bigint/meridian/server/join"
	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/presence"
	"github.com/bigint/meridian/server/regions"
	"github.com/bigint/meridian/server/servers"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
	"github.com/bigint/meridian/server/world"
)

// stateFor builds what the server should run. A unit that can't be built is left out and
// kept off the removals, so the node keeps running what it has.
func stateFor(ctx context.Context, world *world.World, st *store.Store, v *vault.Vault, server *servers.Server, started presence.Started) (proto.Desired, error) {
	desired := proto.Desired{
		Server: server.ID,
		Subnet: join.SubnetOf(server.NodeIndex),
	}
	servers := world.Servers()
	desired.Servers = privateAddresses(servers)
	desired.Subnets = subnets(servers, server.ID)
	targets := world.Targets
	// Only a node serves: a builder runs no connector.
	if server.IsLiveNode() {
		if err := addServing(ctx, world, st, v, server, started, &desired); err != nil {
			return proto.Desired{}, err
		}
	}
	placed := map[string]bool{}
	for _, id := range targets.On(server.ID) {
		svc, ok := world.Service(id)
		if !ok {
			continue
		}
		// A service moving here with its volume runs only once the old node sent its data.
		var volumeFrom *uuid.UUID
		if m, moving := targets.Moving(id); moving {
			from := m.Deployment
			volumeFrom = &from
			if !volumeReady(ctx, st, from) {
				placed[service.Key(id)] = true
				continue
			}
		}
		if svc.Current == nil {
			continue
		}
		var registry *netip.Addr
		if builderID := svc.Current.BuilderID; builderID != nil {
			if builder, ok := world.Server(*builderID); ok {
				address, ok := builder.PrivateIPv4()
				if !ok {
					address = netip.AddrFrom4([4]byte{127, 0, 0, 1})
				}
				registry = &address
			}
		}
		unit, err := unit(v, server, svc, volumeFrom, registry)
		if err != nil {
			slog.Warn("desired state: the service's unit is left as it runs",
				"server_id", server.ID, "service_id", id, "error", err.Error())
			placed[service.Key(id)] = true
			continue
		}
		if unit != nil {
			placed[unit.Key] = true
			desired.Units = append(desired.Units, *unit)
		}
	}
	// A held service keeps its unit as it runs it until the deployment that moves it goes live.
	for _, serviceID := range targets.HeldOn(server.ID) {
		placed[service.Key(serviceID)] = true
	}
	desired.Remove = removals(world.Reported(server.ID), placed)
	desired.Revision = desired.ComputeRevision()
	return desired, nil
}

// addServing adds what a live node needs to serve: the tunnel, routes, names and moves.
func addServing(ctx context.Context, w *world.World, st *store.Store, v *vault.Vault, server *servers.Server, started presence.Started, desired *proto.Desired) error {
	// Only an edge takes public traffic, and the tunnel runs at most so many connectors.
	if w.RunsConnector(server.ID) {
		if sealed := w.Tunnel(); sealed != nil {
			token, err := world.OpenTunnelToken(v, sealed)
			if err != nil {
				return wrap(err)
			}
			desired.Tunnel = &proto.Tunnel{Token: token}
		}
	}
	now := store.Now()
	elsewhere := servedElsewhere(w, server.ID, server.Region, now, started)
	if server.Edge {
		desired.Routes = elsewhere.Routes
	}
	desired.Internal = elsewhere.Internal
	desired.ProxyPeers = proxyPeers(w.Targets.Fleet.Nodes, server.ID)
	desired.Region = server.Region
	desired.Name = server.Name
	desired.DropVolumes = w.Dropped(now)
	for _, moving := range w.Targets.MovingFrom(server.ID) {
		desired.Exports = append(desired.Exports, proto.Export{
			Service:    moving.Service,
			Deployment: moving.Move.Deployment,
			Upload:     !volumeReady(ctx, st, moving.Move.Deployment),
			Volume:     moving.Move.Volume,
		})
	}
	return nil
}

func removals(reported []world.Reported, placed map[string]bool) []string {
	removals := []string{}
	for _, r := range reported {
		if !placed[r.UnitKey] && r.Status != proto.UnitStatusRemoved {
			removals = append(removals, r.UnitKey)
		}
	}
	return removals
}

func privateAddresses(servers []*servers.Server) []netip.Addr {
	set := map[netip.Addr]bool{}
	for _, s := range servers {
		if ip, ok := s.PrivateIPv4(); ok {
			set[ip] = true
		}
	}
	return sortedAddrs(set)
}

// subnets is every other node's containers' subnet, sorted.
func subnets(servers []*servers.Server, serverID uuid.UUID) []string {
	set := map[string]bool{}
	for _, s := range servers {
		if s.ID == serverID || s.NodeIndex == nil {
			continue
		}
		set[join.Subnet(*s.NodeIndex)] = true
	}
	return slices.Sorted(maps.Keys(set))
}

// proxyPeers is each node proxy's address, plus a control node's private address.
func proxyPeers(nodes []servers.Server, serverID uuid.UUID) []netip.Addr {
	peers := map[netip.Addr]bool{}
	for _, node := range nodes {
		if node.ID == serverID {
			continue
		}
		if node.HasRole(servers.RoleControl) {
			if ip, ok := node.PrivateIPv4(); ok {
				peers[ip] = true
			}
		}
		if node.ProxyAddress != nil {
			if addr, err := netip.ParseAddrPort(*node.ProxyAddress); err == nil {
				peers[addr.Addr()] = true
			}
		}
	}
	return sortedAddrs(peers)
}

func sortedAddrs(set map[netip.Addr]bool) []netip.Addr {
	return slices.SortedFunc(maps.Keys(set), func(a, b netip.Addr) int { return a.Compare(b) })
}

// running is a copy of a service a node has up. left: the service no longer runs there.
type running struct {
	service uuid.UUID
	node    servers.Server
	address netip.Addr
	left    bool
}

type elsewhere struct {
	Routes   map[string][]string
	Internal map[uuid.UUID]map[string][]netip.Addr
}

// servedElsewhere is where other nodes serve each service. A copy left on a node the service no
// longer runs on is being removed, so it counts only while no node it runs on has one up. A volume
// service's never does: it has other data. Proxies are grouped by their node's region, "" for none.
func servedElsewhere(world *world.World, serverID uuid.UUID, edgeRegion *string, now time.Time, started presence.Started) elsewhere {
	targets := world.Targets
	proxies := map[uuid.UUID]map[string]map[string]bool{}
	addresses := map[uuid.UUID]map[netip.Addr]bool{}
	var copies []running
	// The services a node they run on has a copy of up, this node included.
	settled := map[uuid.UUID]bool{}
	for _, node := range targets.Fleet.Nodes {
		seen := presence.Default.Seen(node.ID).Over(node.LastSeenAt, node.NodeSeenAt)
		for _, r := range world.Reported(node.ID) {
			if r.Status == proto.UnitStatusRemoved {
				continue
			}
			service, ip, ok := serving(r, node, seen, targets, now, started)
			if !ok {
				continue
			}
			left := !targets.Runs(service, node.ID) && !targets.Holds(service, node.ID)
			if !left {
				settled[service] = true
			}
			if node.ID != serverID {
				copies = append(copies, running{service, node, ip, left})
			}
		}
	}
	for _, c := range copies {
		if c.left && settled[c.service] {
			continue
		}
		if c.node.ProxyAddress != nil {
			region := ""
			if c.node.Region != nil {
				region = *c.node.Region
			}
			if proxies[c.service] == nil {
				proxies[c.service] = map[string]map[string]bool{}
			}
			if proxies[c.service][region] == nil {
				proxies[c.service][region] = map[string]bool{}
			}
			proxies[c.service][region][*c.node.ProxyAddress] = true
		}
		if addresses[c.service] == nil {
			addresses[c.service] = map[netip.Addr]bool{}
		}
		addresses[c.service][c.address] = true
	}
	out := elsewhere{
		Routes:   map[string][]string{},
		Internal: map[uuid.UUID]map[string][]netip.Addr{},
	}
	for _, service := range slices.SortedFunc(maps.Keys(proxies), placement.CompareUUID) {
		svc, ok := world.Service(service)
		if !ok {
			continue
		}
		group := nearestGroup(proxies[service], edgeRegion)
		for _, name := range svc.Domains {
			out.Routes[name] = slices.Sorted(maps.Keys(group))
		}
	}
	// Every project's, not only those here: the node's firewall drops what arrives from another
	// project's address, and its resolver answers each container only its own project's names.
	for _, service := range slices.SortedFunc(maps.Keys(addresses), placement.CompareUUID) {
		svc, ok := world.Service(service)
		if !ok {
			continue
		}
		project := svc.Named.ProjectID
		if out.Internal[project] == nil {
			out.Internal[project] = map[string][]netip.Addr{}
		}
		out.Internal[project][svc.Named.Name] = sortedAddrs(addresses[service])
	}
	return out
}

// nearestGroup is the proxies in the edge's own region, else in the nearest region; a
// missing region is the farthest. groups is never empty.
func nearestGroup(groups map[string]map[string]bool, edgeRegion *string) map[string]bool {
	var from *regions.Region
	if edgeRegion != nil {
		if region, ok := regions.Get(*edgeRegion); ok {
			from = &region
		}
	}
	distance := func(code string) float64 {
		to, ok := regions.Get(code)
		if from == nil || !ok {
			return math.Inf(1)
		}
		return regions.DistanceKm(from.Latitude, from.Longitude, to.Latitude, to.Longitude)
	}
	keys := slices.Sorted(maps.Keys(groups))
	best := keys[0]
	for _, key := range keys[1:] {
		dKey, dBest := distance(key), distance(best)
		if dKey < dBest || (dKey == dBest && best == "") {
			best = key
		}
	}
	return groups[best]
}

func serving(r world.Reported, node servers.Server, seen presence.Seen, targets *placement.Targets, now time.Time, started presence.Started) (uuid.UUID, netip.Addr, bool) {
	service, ok := service.ServiceOf(r.UnitKey)
	if !ok {
		return uuid.UUID{}, netip.Addr{}, false
	}
	if !targets.Runs(service, node.ID) && !targets.Holds(service, node.ID) && targets.HasVolume(service) {
		return uuid.UUID{}, netip.Addr{}, false
	}
	if r.Address == nil {
		return uuid.UUID{}, netip.Addr{}, false
	}
	ip, err := netip.ParseAddr(*r.Address)
	if err != nil || !contains(proto.ContainerRange, ip) {
		return uuid.UUID{}, netip.Addr{}, false
	}
	snapshotsStale := presence.StaleAt(presence.HeardSince(seen.Agent, started, presence.StaleAfter), now)
	if snapshotsStale && !presence.NodeHeard(seen.Node, now, started) {
		return uuid.UUID{}, netip.Addr{}, false
	}
	return service, ip, true
}

// unit is the unit on the server of the service's current deployment, which it must have; nil
// while that has no image. volumeFrom is the move whose volume it waits on, registry the builder
// it pulls from.
func unit(v *vault.Vault, server *servers.Server, svc *world.Service, volumeFrom *uuid.UUID, registry *netip.Addr) (*proto.Unit, error) {
	named := svc.Named
	d := *svc.Current
	if d.Image == nil {
		return nil, nil
	}
	image := *d.Image
	vars, err := service.OpenDeploymentVariables(v, named.ID, d.Variables)
	if err != nil {
		return nil, wrap(err)
	}
	settings := d.Settings
	// Credentials go only with an image from their own registry; a node never hands them to another.
	var registryAuth *proto.RegistryAuth
	if svc.Credentials != nil && settings.Source.Kind == service.SourceKindImage {
		auth, err := svc.Credentials.Open(v, image)
		if err != nil {
			return nil, wrap(err)
		}
		registryAuth = auth
	}
	privateDomain := proto.PrivateDomain(named.Name)
	names := service.Names{
		Service:       named.Name,
		PrivateDomain: privateDomain,
		Node:          server.Name,
	}
	// The first domain added is the service's public one.
	if len(svc.Domains) > 0 {
		names.PublicDomain = svc.Domains[0]
	}
	if server.Region != nil {
		names.Region = *server.Region
	}
	if d.CommitSHA != nil {
		names.Commit = *d.CommitSHA
	}
	var command []string
	if settings.StartCommand != nil {
		command = []string{"sh", "-c", *settings.StartCommand}
	}
	// Settings are checked when saved; only the retries have no upper bound there.
	if settings.Restart.MaxRetries > math.MaxUint32 {
		return nil, settingsError(d.ID)
	}
	unit := proto.Unit{
		Key:           service.Key(named.ID),
		Project:       named.ProjectID,
		Service:       named.ID,
		Deployment:    d.ID,
		Image:         image,
		Command:       command,
		Env:           service.Env(settings, vars, names),
		Port:          uint16(settings.Port),
		Domains:       svc.Domains,
		HealthPath:    settings.HealthPath,
		HealthTimeout: uint32(settings.HealthTimeout),
		Restart: proto.Restart{
			Policy:     settings.Restart.Policy,
			MaxRetries: uint32(settings.Restart.MaxRetries),
		},
		PrivateDomain: privateDomain,
		VolumeFrom:    volumeFrom,
		MemoryMiB:     uint32(settings.MemoryMib),
		CPUMillicores: uint32(settings.CPUMillicores),
		RegistryAuth:  registryAuth,
	}
	if settings.Volume != nil {
		path := settings.Volume.Path
		id := settings.Volume.ID
		unit.Volume = &path
		unit.VolumeID = &id
	}
	unit.Fingerprint = unit.ComputeFingerprint()
	// After the fingerprint, so a builder that moves doesn't redeploy everything.
	if registry != nil && settings.Source.Kind != service.SourceKindImage {
		unit.Image = builds.PullFrom(unit.Image, *registry)
	}
	return &unit, nil
}
