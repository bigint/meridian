// Package dns is the private resolver: the node's side, which keeps its container and writes the
// names it answers, and the resolver itself, `meridian-node dns`. The resolver runs in its own
// container with `SO_REUSEPORT`, so it answers while meridian-node restarts.
package dns

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/google/uuid"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

const (
	port        = 53
	dir         = "/var/lib/meridian-node/dns"
	tableFile   = "table.json"
	instanceEnv = "MERIDIAN_DNS_INSTANCE"
)

func tablePath() string {
	return filepath.Join(dir, tableFile)
}

func readyPath(instance string) string {
	return filepath.Join(dir, instance+".ready")
}

// wanted is what the node tells the resolver, through table.json.
type wanted struct {
	Gateway *netip.Addr `json:"gateway"`
	Subnet  *string     `json:"subnet"`
	// Lowercase, without the root's dot; this node's own copy first.
	Names   map[uuid.UUID]map[string][]netip.Addr `json:"names"`
	Callers map[netip.Addr]uuid.UUID              `json:"callers"`
}

func (w wanted) clone() wanted {
	names := make(map[uuid.UUID]map[string][]netip.Addr, len(w.Names))
	for project, entries := range w.Names {
		copied := make(map[string][]netip.Addr, len(entries))
		for name, addresses := range entries {
			copied[name] = slices.Clone(addresses)
		}
		names[project] = copied
	}
	callers := maps.Clone(w.Callers)
	if callers == nil {
		callers = map[netip.Addr]uuid.UUID{}
	}
	clone := wanted{Names: names, Callers: callers}
	if w.Gateway != nil {
		gateway := *w.Gateway
		clone.Gateway = &gateway
	}
	if w.Subnet != nil {
		subnet := *w.Subnet
		clone.Subnet = &subnet
	}
	return clone
}

// Resolver is the node's side of the private resolver: its container, and the names it answers.
type Resolver struct {
	image    string
	shutdown context.Context
	mu       sync.Mutex
	wanted   wanted
	// What table.json holds, so an unchanged table isn't written again.
	saved []byte
	// The last failure warned of, so it isn't warned of again each pass.
	failing *string
}

// NewResolver starts from what was last written, so a resolver that outlived a restart keeps its
// names.
func NewResolver(image string, shutdown context.Context) *Resolver {
	saved, _ := os.ReadFile(tablePath())
	var last wanted
	if err := json.Unmarshal(saved, &last); err != nil {
		last = wanted{}
	}
	return &Resolver{
		image:    image,
		shutdown: shutdown,
		wanted:   last,
		saved:    saved,
	}
}

// Serve has the resolver answer on the bridge's gateway, to the bridge's subnet.
func (r *Resolver) Serve(engine *docker.Engine, gateway netip.Addr, subnet string) {
	err := r.change(func(w *wanted) {
		w.Gateway = &gateway
		w.Subnet = &subnet
	})
	if err == nil {
		err = keep(engine, r.image, r.shutdown)
	}
	if err != nil {
		r.warnOnce(err.Error())
		return
	}
	r.failing = nil
}

// Upgrade moves the resolver to this node's image.
func (r *Resolver) Upgrade(engine *docker.Engine) {
	if err := upgrade(engine, r.image, r.shutdown); err != nil {
		slog.Warn("private DNS: " + err.Error())
	}
}

// Stop removes the resolver.
func (r *Resolver) Stop(engine *docker.Engine) {
	removed, err := remove(engine)
	if err != nil {
		r.warnOnce(err.Error())
		return
	}
	if removed {
		slog.Info("private DNS stopped")
	}
}

// Update sets the names each project's containers may ask for, and which project each caller is in.
func (r *Resolver) Update(local map[uuid.UUID]map[string][]netip.Addr, internal map[uuid.UUID]map[string][]netip.Addr, callers map[netip.Addr]uuid.UUID) {
	names := map[uuid.UUID]map[string][]netip.Addr{}
	add := func(project uuid.UUID, name string, addresses []netip.Addr) {
		entries, ok := names[project]
		if !ok {
			entries = map[string][]netip.Addr{}
			names[project] = entries
		}
		entry, ok := entries[name]
		if !ok {
			entry = []netip.Addr{}
		}
		for _, address := range addresses {
			if !slices.Contains(entry, address) {
				entry = append(entry, address)
			}
		}
		entries[name] = entry
	}
	for _, project := range sortedProjects(local) {
		services := local[project]
		for _, name := range slices.Sorted(maps.Keys(services)) {
			add(project, normalize(name), services[name])
		}
	}
	for _, project := range sortedProjects(internal) {
		services := internal[project]
		for _, service := range slices.Sorted(maps.Keys(services)) {
			var addresses []netip.Addr
			for _, address := range services[service] {
				if address.Is4() {
					addresses = append(addresses, address)
				}
			}
			add(project, normalize(proto.PrivateDomain(service)), addresses)
		}
	}
	err := r.change(func(w *wanted) {
		w.Names = names
		w.Callers = callers
	})
	if err != nil {
		slog.Warn("private DNS: " + err.Error())
	}
}

// Admit lets a container's address ask ahead of the next update, so the deploy's health check can
// resolve its project's names.
func (r *Resolver) Admit(address netip.Addr, project uuid.UUID) {
	err := r.change(func(w *wanted) {
		w.Callers[address] = project
	})
	if err != nil {
		slog.Warn("private DNS: " + err.Error())
	}
}

func (r *Resolver) change(change func(*wanted)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := r.wanted.clone()
	change(&next)
	data, err := json.Marshal(next)
	if err != nil {
		return fmt.Errorf("encode %s: %w", tableFile, err)
	}
	if !bytes.Equal(data, r.saved) {
		if err := proto.WriteAtomic(tablePath(), data); err != nil {
			return fmt.Errorf("write %s: %w", tableFile, cause(err))
		}
		r.saved = data
	}
	r.wanted = next
	return nil
}

func (r *Resolver) warnOnce(message string) {
	warnOnce(&r.failing, message)
}

func warnOnce(failing **string, message string) {
	if *failing != nil && **failing == message {
		return
	}
	slog.Warn("private DNS: " + message)
	*failing = &message
}

// cause drops the path a file error repeats.
func cause(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

// parseSubnet is an IPv4 network, to tell whether an address is in it.
func parseSubnet(subnet string) (netip.Prefix, bool) {
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil || !prefix.Addr().Is4() {
		return netip.Prefix{}, false
	}
	return prefix.Masked(), true
}

// table is what the resolver answers from.
type table struct {
	Names     map[uuid.UUID]map[string][]netip.Addr
	Callers   map[netip.Addr]uuid.UUID
	Upstreams []netip.AddrPort
}

func normalize(name string) string {
	return lowerASCII(strings.TrimRight(name, "."))
}

func lowerASCII(text string) string {
	lower := []byte(text)
	for i, b := range lower {
		if b >= 'A' && b <= 'Z' {
			lower[i] = b + ('a' - 'A')
		}
	}
	return string(lower)
}

func sortedProjects[V any](m map[uuid.UUID]V) []uuid.UUID {
	return slices.SortedFunc(maps.Keys(m), func(a, b uuid.UUID) int {
		return bytes.Compare(a[:], b[:])
	})
}
