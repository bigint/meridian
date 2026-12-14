package proto

// A node's one socket to Meridian. The node says which desired state it holds; Meridian sends the
// whole state when that isn't the current one, then only what changes. The agent's live line rides
// along: stats and log tails while someone watches.

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"time"

	"github.com/google/uuid"
)

const ControlPath = "/agent/control"

const MaxControlBytes = 8 << 20

// PingEvery is how often Meridian pings; each side gives up on the other after SilentFor, soon
// enough that a live page notices a dead socket.
const (
	PingEvery = 3 * time.Second
	SilentFor = 15 * time.Second
)

// FromNode is what a node sends. Type says which of the other fields is set.
type FromNode struct {
	Type FromNodeType
	// Have: the revision the node holds; nil asks for the whole state.
	Revision *string
	// Hello asks for the live line; again after `rejected`.
	MachineID string
	Stats     *StatsFrame
	Logs      *LogsFrame
}

type FromNodeType string

const (
	FromNodeHave  FromNodeType = "have"
	FromNodeHello FromNodeType = "hello"
	FromNodeStats FromNodeType = "stats"
	FromNodeLogs  FromNodeType = "logs"
)

// MarshalJSONTo writes the type in "type", next to the fields of what it carries.
func (m FromNode) MarshalJSONTo(enc *jsontext.Encoder) error {
	switch m.Type {
	case FromNodeHave:
		return json.MarshalEncode(enc, struct {
			Type     FromNodeType `json:"type"`
			Revision *string      `json:"revision"`
		}{m.Type, m.Revision})
	case FromNodeHello:
		return json.MarshalEncode(enc, struct {
			Type      FromNodeType `json:"type"`
			MachineID string       `json:"machine_id"`
		}{m.Type, m.MachineID})
	case FromNodeStats:
		return json.MarshalEncode(enc, struct {
			Type  FromNodeType `json:"type"`
			Stats *StatsFrame  `json:",embed"`
		}{m.Type, m.Stats})
	case FromNodeLogs:
		var logs LogsFrame
		if m.Logs != nil {
			logs = *m.Logs
		}
		if logs.Batch != nil {
			return json.MarshalEncode(enc, struct {
				Type  FromNodeType `json:"type"`
				Batch *LogBatch    `json:",embed"`
			}{m.Type, logs.Batch})
		}
		return json.MarshalEncode(enc, struct {
			Type  FromNodeType `json:"type"`
			Reply *LogReply    `json:",embed"`
		}{m.Type, logs.Reply})
	}
	return fmt.Errorf("unknown message type %q", m.Type)
}

func (m *FromNode) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	data, err := dec.ReadValue()
	if err != nil {
		return err
	}
	var fields struct {
		Type      FromNodeType `json:"type"`
		Revision  *string      `json:"revision"`
		MachineID string       `json:"machine_id"`
	}
	if err := json.Unmarshal(data, &fields, dec.Options()); err != nil {
		return err
	}
	*m = FromNode{Type: fields.Type}
	switch fields.Type {
	case FromNodeHave:
		m.Revision = fields.Revision
		return nil
	case FromNodeHello:
		m.MachineID = fields.MachineID
		return nil
	case FromNodeStats:
		m.Stats = new(StatsFrame)
		return json.Unmarshal(data, m.Stats, dec.Options())
	case FromNodeLogs:
		m.Logs = new(LogsFrame)
		return json.Unmarshal(data, m.Logs, dec.Options())
	}
	return fmt.Errorf("unknown message type %q", fields.Type)
}

// ToNode is what a node gets. Type says which of the other fields is set.
type ToNode struct {
	Type    ToNodeType
	Desired *Desired
	Change  *Change
	// Watch and Tail.
	Seconds uint32
	// Tail.
	Container string
	Backlog   uint32
}

type ToNodeType string

const (
	ToNodeDesired ToNodeType = "desired"
	ToNodeChange  ToNodeType = "change"
	// ToNodeReady: the hello is taken, live frames may flow.
	ToNodeReady ToNodeType = "ready"
	// ToNodeRejected: Meridian doesn't know this machine yet, say hello again soon.
	ToNodeRejected ToNodeType = "rejected"
	// ToNodeRefused: the token was revoked.
	ToNodeRefused ToNodeType = "refused"
	ToNodeWatch   ToNodeType = "watch"
	ToNodeTail    ToNodeType = "tail"
)

// MarshalJSONTo writes the type in "type", next to the fields of what it carries.
func (m ToNode) MarshalJSONTo(enc *jsontext.Encoder) error {
	switch m.Type {
	case ToNodeDesired:
		return json.MarshalEncode(enc, struct {
			Type    ToNodeType `json:"type"`
			Desired *Desired   `json:",embed"`
		}{m.Type, m.Desired})
	case ToNodeChange:
		return json.MarshalEncode(enc, struct {
			Type   ToNodeType `json:"type"`
			Change *Change    `json:",embed"`
		}{m.Type, m.Change})
	case ToNodeReady, ToNodeRejected, ToNodeRefused:
		return json.MarshalEncode(enc, struct {
			Type ToNodeType `json:"type"`
		}{m.Type})
	case ToNodeWatch:
		return json.MarshalEncode(enc, struct {
			Type    ToNodeType `json:"type"`
			Seconds uint32     `json:"seconds"`
		}{m.Type, m.Seconds})
	case ToNodeTail:
		return json.MarshalEncode(enc, struct {
			Type      ToNodeType `json:"type"`
			Container string     `json:"container"`
			Seconds   uint32     `json:"seconds"`
			Backlog   uint32     `json:"backlog"`
		}{m.Type, m.Container, m.Seconds, m.Backlog})
	}
	return fmt.Errorf("unknown message type %q", m.Type)
}

func (m *ToNode) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	data, err := dec.ReadValue()
	if err != nil {
		return err
	}
	var fields struct {
		Type      ToNodeType `json:"type"`
		Seconds   uint32     `json:"seconds"`
		Container string     `json:"container"`
		Backlog   uint32     `json:"backlog"`
	}
	if err := json.Unmarshal(data, &fields, dec.Options()); err != nil {
		return err
	}
	*m = ToNode{Type: fields.Type}
	switch fields.Type {
	case ToNodeDesired:
		m.Desired = new(Desired)
		return json.Unmarshal(data, m.Desired, dec.Options())
	case ToNodeChange:
		m.Change = new(Change)
		return json.Unmarshal(data, m.Change, dec.Options())
	case ToNodeReady, ToNodeRejected, ToNodeRefused:
		return nil
	case ToNodeWatch:
		m.Seconds = fields.Seconds
		return nil
	case ToNodeTail:
		m.Container = fields.Container
		m.Seconds = fields.Seconds
		m.Backlog = fields.Backlog
		return nil
	}
	return fmt.Errorf("unknown message type %q", fields.Type)
}

// Change is what turns the state at From into the one at Revision.
type Change struct {
	From     string `json:"from"`
	Revision string `json:"revision"`
	// New or changed, whole.
	Units      []Unit              `json:"units,omitempty"`
	UnitsGone  []string            `json:"units_gone,omitempty"`
	Routes     map[string][]string `json:"routes,omitempty"`
	RoutesGone []string            `json:"routes_gone,omitempty"`
	// Everything else, whole, when any of it moved.
	Rest *Rest `json:"rest,omitzero"`
}

type Rest struct {
	Server       uuid.UUID                             `json:"server"`
	Subnet       *string                               `json:"subnet"`
	ProxyPeers   []netip.Addr                          `json:"proxy_peers"`
	Region       *string                               `json:"region"`
	Name         string                                `json:"name,omitempty"`
	Internal     map[uuid.UUID]map[string][]netip.Addr `json:"internal"`
	Servers      []netip.Addr                          `json:"servers,omitempty"`
	Subnets      []string                              `json:"subnets,omitempty"`
	Remove       []string                              `json:"remove"`
	DropVolumes  []uuid.UUID                           `json:"drop_volumes"`
	Exports      []Export                              `json:"exports"`
	Public       bool                                  `json:"public,omitempty"`
	ProbeTargets []ProbeTarget                         `json:"probe_targets,omitempty"`
	Nameserver   *Nameserver                           `json:"nameserver,omitzero"`
	Certificates []CertRef                             `json:"certificates,omitempty"`
}

func (d Desired) rest() Rest {
	return Rest{
		Server:       d.Server,
		Subnet:       d.Subnet,
		ProxyPeers:   d.ProxyPeers,
		Region:       d.Region,
		Name:         d.Name,
		Internal:     d.Internal,
		Servers:      d.Servers,
		Subnets:      d.Subnets,
		Remove:       d.Remove,
		DropVolumes:  d.DropVolumes,
		Exports:      d.Exports,
		Public:       d.Public,
		ProbeTargets: d.ProbeTargets,
		Nameserver:   d.Nameserver,
		Certificates: d.Certificates,
	}
}

// ChangeFrom is what turns old into this.
func (d Desired) ChangeFrom(old Desired) Change {
	before := unitsByKey(old.Units)
	now := unitsByKey(d.Units)
	change := Change{From: old.Revision, Revision: d.Revision}
	for _, key := range slices.Sorted(maps.Keys(now)) {
		unit, known := before[key]
		if !known || !sameJSON(unit, now[key]) {
			change.Units = append(change.Units, now[key])
		}
	}
	for _, key := range slices.Sorted(maps.Keys(before)) {
		if _, kept := now[key]; !kept {
			change.UnitsGone = append(change.UnitsGone, key)
		}
	}
	for host, to := range d.Routes {
		was, known := old.Routes[host]
		if !known || !slices.Equal(was, to) {
			if change.Routes == nil {
				change.Routes = map[string][]string{}
			}
			change.Routes[host] = to
		}
	}
	for _, host := range slices.Sorted(maps.Keys(old.Routes)) {
		if _, kept := d.Routes[host]; !kept {
			change.RoutesGone = append(change.RoutesGone, host)
		}
	}
	rest := d.rest()
	if !sameJSON(rest, old.rest()) {
		change.Rest = &rest
	}
	return change
}

// Changed is this state with the change made, if the change starts here and ends where it says.
func (d Desired) Changed(change Change) (Desired, bool) {
	if change.From != d.Revision {
		return Desired{}, false
	}
	units := unitsByKey(d.Units)
	for _, key := range change.UnitsGone {
		delete(units, key)
	}
	for _, unit := range change.Units {
		units[unit.Key] = unit
	}
	routes := map[string][]string{}
	maps.Copy(routes, d.Routes)
	for _, host := range change.RoutesGone {
		delete(routes, host)
	}
	maps.Copy(routes, change.Routes)
	rest := d.rest()
	if change.Rest != nil {
		rest = *change.Rest
	}
	next := Desired{
		Server:       rest.Server,
		Subnet:       rest.Subnet,
		Routes:       routes,
		ProxyPeers:   rest.ProxyPeers,
		Region:       rest.Region,
		Name:         rest.Name,
		Internal:     rest.Internal,
		Servers:      rest.Servers,
		Subnets:      rest.Subnets,
		Remove:       rest.Remove,
		DropVolumes:  rest.DropVolumes,
		Exports:      rest.Exports,
		Public:       rest.Public,
		ProbeTargets: rest.ProbeTargets,
		Nameserver:   rest.Nameserver,
		Certificates: rest.Certificates,
	}
	for _, key := range slices.Sorted(maps.Keys(units)) {
		next.Units = append(next.Units, units[key])
	}
	next.Revision = next.ComputeRevision()
	if next.Revision != change.Revision {
		return Desired{}, false
	}
	return next, true
}

func unitsByKey(units []Unit) map[string]Unit {
	byKey := make(map[string]Unit, len(units))
	for _, unit := range units {
		byKey[unit.Key] = unit
	}
	return byKey
}
