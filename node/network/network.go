// Package network is the node's firewall: who may reach whom among containers, the server and
// builds.
package network

import (
	"context"
	"maps"
	"net/netip"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Network is the Docker network apps, the proxy and the tunnel join; its bridge has the same name.
const Network = "meridian"

// Longer than a listing of Docker takes.
const admittedFor = 10 * time.Second

type admission struct {
	project uuid.UUID
	at      time.Time
}

type Firewall struct {
	shutdown context.Context
	// Held while the rules are written. isolated is what the rules among containers were last
	// written from; none until Apply has written them.
	isolatedMu sync.Mutex
	isolated   *Isolation
	// Whether containers may have connected with no rules in place, as after a boot, where Docker
	// starts them before meridian-node runs. The rules let what is connected go on.
	unguarded bool
	// Containers let in as they started, kept while a listing of Docker taken before may miss them.
	admittedMu sync.Mutex
	admitted   map[netip.Addr]admission
}

// NewFirewall writes nothing yet; shutdown stops a command it runs.
func NewFirewall(shutdown context.Context) *Firewall {
	return &Firewall{
		shutdown: shutdown,
		admitted: map[netip.Addr]admission{},
	}
}

// Isolate writes the rules among containers again only if who may reach whom has changed. Before
// Apply has written them there is nothing to keep current.
func (f *Firewall) Isolate(isolation Isolation) error {
	return f.change(func(Isolation) Isolation { return isolation })
}

// Relist is who runs here now, as Docker lists them: taken up between passes, so a container
// Docker restarted on another address, or an address another project took, waits for no pass.
func (f *Firewall) Relist(local map[netip.Addr]uuid.UUID) error {
	return f.change(func(have Isolation) Isolation {
		have.Local = local
		return have
	})
}

// change makes the rules from those in force, under one lock: no change is written over by one
// made from what was in force before it.
func (f *Firewall) change(next func(Isolation) Isolation) error {
	f.isolatedMu.Lock()
	if f.isolated == nil {
		f.isolatedMu.Unlock()
		return nil
	}
	isolation := f.withAdmitted(next(*f.isolated))
	if f.isolated.equal(isolation) {
		f.isolatedMu.Unlock()
		return nil
	}
	return f.put(isolation)
}

// put writes isolation, keeps it as the rules in force, then cuts the connections of addresses
// that left a project or this server. It is called holding isolatedMu, and lets it go.
func (f *Firewall) put(isolation Isolation) error {
	var left []netip.Addr
	if f.isolated != nil {
		left = f.isolated.left(isolation)
	}
	if err := f.write(isolation); err != nil {
		f.isolatedMu.Unlock()
		return err
	}
	f.isolated = &isolation
	f.isolatedMu.Unlock()
	f.cut(left)
	return nil
}

// withAdmitted is a copy of isolation with the containers just let in: a listing taken before a
// container started still counts it. Only Local is copied, as only Local changes.
func (f *Firewall) withAdmitted(isolation Isolation) Isolation {
	f.admittedMu.Lock()
	defer f.admittedMu.Unlock()
	local := maps.Clone(isolation.Local)
	if local == nil {
		local = map[netip.Addr]uuid.UUID{}
	}
	isolation.Local = local
	for address, admitted := range f.admitted {
		if time.Since(admitted.at) >= admittedFor {
			delete(f.admitted, address)
			continue
		}
		isolation.Local[address] = admitted.project
	}
	return isolation
}

// Admit lets a container that just started reach its project, and be reached, before a pass
// lists it.
func (f *Firewall) Admit(address netip.Addr, project uuid.UUID) error {
	f.admittedMu.Lock()
	f.admitted[address] = admission{project: project, at: time.Now()}
	f.admittedMu.Unlock()
	return f.change(func(have Isolation) Isolation { return have })
}
