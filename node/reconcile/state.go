package reconcile

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/netip"
	"os"
	"slices"
	"syscall"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// savedState is what the node keeps on disk between runs.
type savedState struct {
	Server *uuid.UUID                  `json:"server,omitzero"`
	Units  map[string]unitRecord       `json:"units"`
	Unsent map[string]proto.UnitReport `json:"unsent"`
	Proxy  *string                     `json:"proxy,omitzero"`
	// Whether Meridian has the proxy's listener.
	ProxySent bool                    `json:"proxy_sent"`
	Exporting map[uuid.UUID]uuid.UUID `json:"exporting,omitempty"`
	Restored  map[uuid.UUID]uuid.UUID `json:"restored,omitempty"`
}

// ensure gives every map a value, so entries can be added.
func (s *savedState) ensure() {
	if s.Units == nil {
		s.Units = map[string]unitRecord{}
	}
	if s.Unsent == nil {
		s.Unsent = map[string]proto.UnitReport{}
	}
	if s.Exporting == nil {
		s.Exporting = map[uuid.UUID]uuid.UUID{}
	}
	if s.Restored == nil {
		s.Restored = map[uuid.UUID]uuid.UUID{}
	}
}

// offlineState is the last desired state's parts the node needs to keep serving while Meridian is out
// of reach.
type offlineState struct {
	Subnet     *string                               `json:"subnet"`
	Routes     map[string][]string                   `json:"routes"`
	ProxyPeers []netip.Addr                          `json:"proxy_peers"`
	Region     *string                               `json:"region"`
	Name       string                                `json:"name"`
	Internal   map[uuid.UUID]map[string][]netip.Addr `json:"internal"`
	Private    map[uuid.UUID]privateNet              `json:"private"`
	Servers    []netip.Addr                          `json:"servers"`
	Subnets    []string                              `json:"subnets"`
	// This server, and whether it takes visitors.
	Server     uuid.UUID         `json:"server"`
	Public     bool              `json:"public,omitempty"`
	Nameserver *proto.Nameserver `json:"nameserver,omitzero"`
	// Meridian's own address, for the proxy's ACME challenges.
	Meridian string `json:"meridian,omitempty"`
	// Every public domain this proxy routes, here or to another node.
	Domains []string `json:"domains,omitempty"`
}

type privateNet struct {
	Project uuid.UUID `json:"project"`
	Name    string    `json:"name"`
}

func (o *offlineState) Peering() proto.Peering {
	routes := make(proto.Routes, len(o.Routes))
	for domain, targets := range o.Routes {
		routes[domain] = append([]string(nil), targets...)
	}
	peering := proto.Peering{
		Routes:   routes,
		Peers:    append(proto.Peers(nil), o.ProxyPeers...),
		Region:   o.Region,
		Name:     o.Name,
		Meridian: o.Meridian,
		Public:   o.Public,
	}
	if o.Server != uuid.Nil {
		peering.Server = o.Server.String()
	}
	if o.Public {
		peering.Nameserver = o.Nameserver
	}
	return peering
}

func offlineFrom(desired *proto.Desired, meridian string) *offlineState {
	private := make(map[uuid.UUID]privateNet, len(desired.Units))
	domains := map[string]struct{}{}
	for _, unit := range desired.Units {
		private[unit.Service] = privateNet{Project: unit.Project, Name: unit.PrivateDomain}
		for _, domain := range unit.Domains {
			domains[domain] = struct{}{}
		}
	}
	for domain := range desired.Routes {
		domains[domain] = struct{}{}
	}
	return &offlineState{
		Subnet:     desired.Subnet,
		Routes:     desired.Routes,
		ProxyPeers: desired.ProxyPeers,
		Region:     desired.Region,
		Name:       desired.Name,
		Internal:   desired.Internal,
		Servers:    desired.Servers,
		Subnets:    desired.Subnets,
		Private:    private,
		Server:     desired.Server,
		Public:     desired.Public,
		Nameserver: desired.Nameserver,
		Meridian:   meridian,
		Domains:    slices.Sorted(maps.Keys(domains)),
	}
}

type unitRecord struct {
	Service     uuid.UUID   `json:"service"`
	Deployment  uuid.UUID   `json:"deployment"`
	App         string      `json:"app"`
	Fingerprint string      `json:"fingerprint"`
	Outcome     unitOutcome `json:",embed"`
	Error       *string     `json:"error,omitzero"`
	Address     *string     `json:"address,omitzero"`
	// Removed once a later image replaces it, so a failed deployment's image doesn't linger.
	Image *string `json:"image,omitzero"`
}

// unitOutcome is how a unit's last apply ended: succeeded, or failed at a time.
type unitOutcome struct {
	Status proto.UnitStatus `json:"status"`
	At     *time.Time       `json:"at,omitzero"`
}

func outcomeSucceeded() unitOutcome {
	return unitOutcome{Status: proto.UnitStatusSucceeded}
}

func outcomeFailed(at time.Time) unitOutcome {
	at = at.UTC()
	return unitOutcome{Status: proto.UnitStatusFailed, At: &at}
}

func (o unitOutcome) Failed() bool {
	return o.Status == proto.UnitStatusFailed
}

// stateStore is a state file with its last written bytes, so the same again isn't written.
type stateStore struct {
	Path  string
	Bytes []byte
}

// storeLoad reads a state file; one that is missing or empty is T's zero value.
func storeLoad[T any](path string) (*stateStore, T, error) {
	var state T
	saved, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, state, fmt.Errorf("read %s: %w", path, ioCause(err))
	}
	if len(saved) > 0 {
		if err := json.Unmarshal(saved, &state); err != nil {
			var zero T
			return nil, zero, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	return &stateStore{Path: path, Bytes: saved}, state, nil
}

// storeLoadDisposable is for a cache: one that can't be read or parsed is treated as absent.
func storeLoadDisposable[T any](path string) (*stateStore, T) {
	store, state, err := storeLoad[T](path)
	if err != nil {
		slog.Warn("starting without it: " + err.Error())
		var zero T
		return &stateStore{Path: path}, zero
	}
	return store, state
}

func (s *stateStore) Save(state any) error {
	data, err := json.Marshal(state, jsontext.WithIndent("  "), json.Deterministic(true))
	if err != nil {
		return fmt.Errorf("encode state: %w", err)
	}
	if bytes.Equal(data, s.Bytes) {
		return nil
	}
	if err := proto.WriteAtomic(s.Path, data); err != nil {
		return fmt.Errorf("write %s: %w", s.Path, ioCause(err))
	}
	s.Bytes = data
	return nil
}

// save saves the state, and the parts kept for when Meridian is out of reach. A pass goes on when it
// fails, as on a full disk, since removals and the sweep are what free one; only a step a restart
// mustn't forget stops for it.
func (n *node) save() error {
	err := n.Store.Save(&n.State)
	if n.Offline != nil {
		if offline := n.OfflineStore.Save(n.Offline); err == nil {
			err = offline
		}
	}
	n.unsaved(err)
	return err
}

// unsaved warns once of a failure to save, and has a full disk swept soon.
func (n *node) unsaved(err error) {
	if err == nil {
		n.SaveFailing = ""
		return
	}
	if n.SaveFailing != err.Error() {
		n.SaveFailing = err.Error()
		slog.Warn("going on with the state not saved: " + err.Error())
	}
	if errors.Is(err, syscall.ENOSPC) && time.Since(n.SweptAt) >= sweepFirst {
		n.SweepAt = time.Now()
	}
}

// ioCause drops the path Go puts in a file error, since the message names it already.
func ioCause(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}
