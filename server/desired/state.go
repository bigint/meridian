package desired

import (
	"context"
	"log/slog"
	"maps"
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/builds"
	"github.com/bigint/meridian/server/deploy"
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
		Subnet: subnetOf(server.NodeIndex),
	}
	servers := world.Servers()
	desired.Servers = privateAddresses(servers)
	desired.Subnets = subnets(servers, server.ID)
	targets := world.Targets
	// Only a node serves: a builder runs no connector.
	if server.IsLiveNode() {
		if err := addServing(ctx, world, st, v, presence.Default, server, started, &desired); err != nil {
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
		d := *svc.Current
		var registry *netip.Addr
		if d.BuilderID != nil {
			for _, builder := range servers {
				if builder.ID != *d.BuilderID {
					continue
				}
				address, ok := builder.PrivateIPv4()
				if !ok {
					address = netip.AddrFrom4([4]byte{127, 0, 0, 1})
				}
				registry = &address
				break
			}
		}
		found := found{
			Domains:     slices.Clone(svc.Domains),
			Credentials: svc.Credentials,
			VolumeFrom:  volumeFrom,
			Registry:    registry,
		}
		unit, err := unit(v, server, svc.Named, d, found)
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
func addServing(ctx context.Context, w *world.World, st *store.Store, v *vault.Vault, presence *presence.Presence, server *servers.Server, started presence.Started, desired *proto.Desired) error {
	// Only an edge takes public traffic, and the tunnel runs at most so many connectors.
	if w.RunsConnector(server.ID) {
		desired.Tunnel = nil
		if sealed := w.Tunnel(); sealed != nil {
			token, err := world.OpenTunnelToken(v, sealed)
			if err != nil {
				return wrap(err)
			}
			desired.Tunnel = &proto.Tunnel{Token: token}
		}
	}
	now := store.Now()
	elsewhere := servedElsewhere(w, presence, server.ID, server.Region, now, started)
	if server.Edge {
		desired.Routes = elsewhere.Routes
	}
	desired.Internal = elsewhere.Internal
	desired.ProxyPeers = proxyPeers(w.Targets.Fleet.Nodes, server.ID)
	if server.Region != nil {
		region := *server.Region
		desired.Region = &region
	}
	desired.Name = strings.TrimSpace(server.Name)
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

// privateAddresses is every server's private address, sorted.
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

type elsewhere struct {
	Routes   map[string][]string
	Internal map[uuid.UUID]map[string][]netip.Addr
}

// regionKey is a node's region in a group of proxies; none sorts first.
type regionKey struct {
	Set  bool
	Code string
}

// servedElsewhere is where other nodes serve each service. A volume service is served only by its
// pinned node; a copy left on a node it moved from has other data.
func servedElsewhere(world *world.World, presence *presence.Presence, serverID uuid.UUID, edgeRegion *string, now time.Time, started presence.Started) elsewhere {
	targets := world.Targets
	proxies := map[uuid.UUID]map[regionKey]map[string]bool{}
	addresses := map[uuid.UUID]map[netip.Addr]bool{}
	for i := range targets.Fleet.Nodes {
		node := targets.Fleet.Nodes[i]
		if node.ID == serverID {
			continue
		}
		seen := presence.Seen(node.ID).Over(node.LastSeenAt, node.NodeSeenAt)
		for _, r := range world.Reported(node.ID) {
			if r.Status == proto.UnitStatusRemoved {
				continue
			}
			service, ip, ok := serving(r, node, seen, targets, now, started)
			if !ok {
				continue
			}
			if node.ProxyAddress != nil {
				region := regionKey{}
				if node.Region != nil {
					region = regionKey{Set: true, Code: *node.Region}
				}
				if proxies[service] == nil {
					proxies[service] = map[regionKey]map[string]bool{}
				}
				if proxies[service][region] == nil {
					proxies[service][region] = map[string]bool{}
				}
				proxies[service][region][*node.ProxyAddress] = true
			}
			if addresses[service] == nil {
				addresses[service] = map[netip.Addr]bool{}
			}
			addresses[service][ip] = true
		}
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
		group, ok := nearestGroup(proxies[service], edgeRegion)
		if !ok {
			continue
		}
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
// missing region is the farthest.
func nearestGroup(groups map[regionKey]map[string]bool, edgeRegion *string) (map[string]bool, bool) {
	var from *regions.Region
	if edgeRegion != nil {
		if region, ok := regions.Get(*edgeRegion); ok {
			from = &region
		}
	}
	distance := func(key regionKey) float64 {
		if from == nil || !key.Set {
			return math.Inf(1)
		}
		to, ok := regions.Get(key.Code)
		if !ok {
			return math.Inf(1)
		}
		return regions.DistanceKm(from.Latitude, from.Longitude, to.Latitude, to.Longitude)
	}
	keys := slices.SortedFunc(maps.Keys(groups), func(a, b regionKey) int {
		if a.Set != b.Set {
			if !a.Set {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Code, b.Code)
	})
	if len(keys) == 0 {
		return nil, false
	}
	best := keys[0]
	for _, key := range keys[1:] {
		dKey, dBest := distance(key), distance(best)
		if dKey < dBest || (dKey == dBest && key.Set && !best.Set) {
			best = key
		}
	}
	return groups[best], true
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

// found is what unit needs beside the service and its deployment, read for every
// service at once.
type found struct {
	Domains     []string
	Credentials *service.Sealed
	VolumeFrom  *uuid.UUID
	Registry    *netip.Addr
}

// fits is n as a uint32, or the settings error.
func fits(n int64, deployment uuid.UUID) (uint32, error) {
	if n < 0 || n > math.MaxUint32 {
		return 0, settingsError(deployment)
	}
	return uint32(n), nil
}

// unit is the deployment's unit on the server; nil while it has no image.
func unit(v *vault.Vault, server *servers.Server, svc service.Named, d deploy.Deployment, found found) (*proto.Unit, error) {
	if d.Image == nil {
		return nil, nil
	}
	image := *d.Image
	vars, err := service.OpenDeploymentVariables(v, svc.ID, d.Variables)
	if err != nil {
		return nil, wrap(err)
	}
	settings := d.Settings
	// Credentials go only with an image from their own registry; a node never hands them to another.
	var registryAuth *proto.RegistryAuth
	if found.Credentials != nil && settings.Source.Kind == service.SourceKindImage {
		auth, err := found.Credentials.Open(v, image)
		if err != nil {
			return nil, wrap(err)
		}
		registryAuth = auth
	}
	privateDomain := proto.PrivateDomain(svc.Name)
	names := service.Names{
		Service:       svc.Name,
		PrivateDomain: privateDomain,
		Node:          strings.TrimSpace(server.Name),
	}
	// The first domain added is the service's public one.
	if len(found.Domains) > 0 {
		names.PublicDomain = found.Domains[0]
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
	if settings.Port < 0 || settings.Port > math.MaxUint16 {
		return nil, settingsError(d.ID)
	}
	healthTimeout, err := fits(settings.HealthTimeout, d.ID)
	if err != nil {
		return nil, err
	}
	maxRetries, err := fits(settings.Restart.MaxRetries, d.ID)
	if err != nil {
		return nil, err
	}
	memory, err := fits(settings.MemoryMib, d.ID)
	if err != nil {
		return nil, err
	}
	cpu, err := fits(settings.CPUMillicores, d.ID)
	if err != nil {
		return nil, err
	}
	unit := proto.Unit{
		Key:           service.Key(svc.ID),
		Project:       svc.ProjectID,
		Service:       svc.ID,
		Deployment:    d.ID,
		Image:         image,
		Command:       command,
		Env:           service.Env(settings, vars, names),
		Port:          uint16(settings.Port),
		Domains:       found.Domains,
		HealthPath:    settings.HealthPath,
		HealthTimeout: healthTimeout,
		Restart: proto.Restart{
			Policy:     settings.Restart.Policy,
			MaxRetries: maxRetries,
		},
		PrivateDomain: privateDomain,
		VolumeFrom:    found.VolumeFrom,
		MemoryMiB:     memory,
		CPUMillicores: cpu,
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
	if found.Registry != nil && settings.Source.Kind != service.SourceKindImage {
		unit.Image = builds.PullFrom(unit.Image, *found.Registry)
	}
	return &unit, nil
}
