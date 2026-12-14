// The X-Meridian-Trace header: `cf:<location> | <region>: <server> > <server> | … | <ray>`, a
// region written once for its servers in a row; taken from a peer only where its forwarding
// headers count.

package main

import (
	"strings"
	"sync/atomic"
	"unicode"
)

const xMeridianTrace = "X-Meridian-Trace"

const (
	groupSep = " | "
	nodeSep  = " > "
	cfPrefix = "cf:"
	// maxNameLen: a server's name is free text; a header takes only this much of it.
	maxNameLen = 32
)

// Node is one server a request passed through.
type Node struct {
	// Nil when it has none.
	Region *string
	Name   string
}

func (n Node) sameRegion(other Node) bool {
	if n.Region == nil || other.Region == nil {
		return n.Region == nil && other.Region == nil
	}
	return *n.Region == *other.Region
}

// Hop is this proxy's place in a trace: its region, if it has one, and its server.
type Hop struct {
	node atomic.Pointer[Node]
}

func newHop(region *string, name string) *Hop {
	hop := &Hop{}
	hop.Set(region, name)
	return hop
}

// Set keeps only the name's ASCII letters, digits and dashes, in lower case.
func (h *Hop) Set(region *string, name string) {
	var kept strings.Builder
	for _, c := range name {
		if kept.Len() == maxNameLen {
			break
		}
		switch {
		case 'a' <= c && c <= 'z', '0' <= c && c <= '9', c == '-':
			kept.WriteRune(c)
		case 'A' <= c && c <= 'Z':
			kept.WriteRune(c + 'a' - 'A')
		}
	}
	name = kept.String()
	if region != nil && *region == "" {
		region = nil
	}
	if region != nil {
		copied := *region
		region = &copied
	}
	if region == nil && name == "" {
		h.node.Store(nil)
		return
	}
	h.node.Store(&Node{Region: region, Name: name})
}

// Get is nil when this proxy has no place in a trace.
func (h *Hop) Get() *Node {
	return h.node.Load()
}

// Trace: one that came through Cloudflare starts with its location and ends with its ray.
type Trace struct {
	HasCloudflare bool
	Location      string
	Ray           string
	Nodes         []Node
}

// traceFromCfRay reads a CF-Ray header, `<ray>-<location>`.
func traceFromCfRay(value string) Trace {
	cut := strings.LastIndex(value, "-")
	if cut < 0 {
		return Trace{}
	}
	return Trace{
		HasCloudflare: true,
		Location:      strings.ToLower(value[cut+1:]),
		Ray:           strings.ToLower(value[:cut]),
	}
}

// parseTrace reads an X-Meridian-Trace header.
func parseTrace(value string) Trace {
	var groups []string
	for _, group := range strings.Split(value, strings.TrimSpace(groupSep)) {
		group = strings.TrimSpace(group)
		if group != "" {
			groups = append(groups, group)
		}
	}
	var trace Trace
	if len(groups) > 1 {
		if location, ok := strings.CutPrefix(groups[0], cfPrefix); ok {
			trace.HasCloudflare = true
			trace.Location = strings.TrimSpace(location)
			trace.Ray = groups[len(groups)-1]
			groups = groups[1 : len(groups)-1]
		}
	}
	for _, group := range groups {
		var region *string
		names := group
		if before, after, found := strings.Cut(group, ":"); found {
			trimmed := strings.TrimSpace(before)
			region = &trimmed
			names = after
		}
		for _, name := range strings.Split(names, strings.TrimSpace(nodeSep)) {
			trace.Nodes = append(trace.Nodes, Node{Region: region, Name: strings.TrimSpace(name)})
		}
	}
	return trace
}

// Then is the trace with hop added, if there is one.
func (t Trace) Then(hop *Node) Trace {
	if hop != nil {
		t.Nodes = append(t.Nodes, *hop)
	}
	return t
}

// Header is the trace as a header value; "" when it is empty or no valid header value.
func (t Trace) Header() string {
	parts := make([]string, 0, len(t.Nodes)+2)
	if t.HasCloudflare {
		parts = append(parts, cfPrefix+t.Location)
	}
	for start := 0; start < len(t.Nodes); {
		end := start + 1
		for end < len(t.Nodes) && t.Nodes[end].sameRegion(t.Nodes[end-1]) {
			end++
		}
		names := make([]string, 0, end-start)
		for _, node := range t.Nodes[start:end] {
			names = append(names, node.Name)
		}
		joined := strings.Join(names, nodeSep)
		if region := t.Nodes[start].Region; region != nil {
			joined = strings.TrimRightFunc(*region+": "+joined, unicode.IsSpace)
		}
		parts = append(parts, joined)
		start = end
	}
	if t.HasCloudflare {
		parts = append(parts, t.Ray)
	}
	value := strings.Join(parts, groupSep)
	if !validHeaderValue(value) {
		return ""
	}
	return value
}
