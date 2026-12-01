package tunnels

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store/db"
)

var (
	entryKey = regexp.MustCompile(`\A  ([\w.-]+):`) // a key directly under accessories:
	topLevel = regexp.MustCompile(`\A[^\s#]`)
	listItem = regexp.MustCompile(`\A\s+- `)
	listHost = regexp.MustCompile(`\A\s+- ["']?([^\s:"'#]+)`)
	indentRe = regexp.MustCompile(`\A\s+`)
)

// ConnectorChange changes which servers run a tunnel's connectors, in the
// connector config's own text. An added server gets a copy of an existing
// connector entry with its host and hostname swapped in; a dropped server
// loses its entry and the comments just above it. Every other line stays as
// it was. Source is the config as it is on the default branch now.
type ConnectorChange struct {
	Tunnel *Tunnel
	Hosts  []string
	Source string
}

// NewConnectorChange keeps the picked hosts once each, in order, without blanks.
func NewConnectorChange(t *Tunnel, hosts []string) *ConnectorChange {
	var out []string
	for _, h := range hosts {
		if h = strings.TrimSpace(h); h != "" && !slices.Contains(out, h) {
			out = append(out, h)
		}
	}
	return &ConnectorChange{Tunnel: t, Hosts: out}
}

func (c *ConnectorChange) Config() db.App { return c.Tunnel.Configs()[0] }
func (c *ConnectorChange) Path() string   { return c.Config().ConfigPath }

func (c *ConnectorChange) Added() []string {
	var out []string
	for _, h := range c.Hosts {
		if !slices.Contains(c.Tunnel.ConnectorHosts(), h) {
			out = append(out, h)
		}
	}
	return out
}

func (c *ConnectorChange) Removed() []string {
	var out []string
	for _, h := range c.Tunnel.ConnectorHosts() {
		if !slices.Contains(c.Hosts, h) {
			out = append(out, h)
		}
	}
	return out
}

func (c *ConnectorChange) Changed() bool { return len(c.Added()) > 0 || len(c.Removed()) > 0 }

func (c *ConnectorChange) removedConnectors() []Connector {
	var out []Connector
	removed := c.Removed()
	for _, conn := range c.Tunnel.Connectors {
		if slices.Contains(removed, conn.Host) {
			out = append(out, conn)
		}
	}
	return out
}

func (c *ConnectorChange) template() Connector {
	for _, conn := range c.Tunnel.Connectors {
		if slices.Contains(c.Hosts, conn.Host) {
			return conn
		}
	}
	return c.Tunnel.Connectors[0]
}

// RemoveCommands stop the dropped connectors: Kamal forgets one once its entry is gone.
func (c *ConnectorChange) RemoveCommands() []string {
	var out []string
	for _, conn := range c.removedConnectors() {
		out = append(out, AccessoryCommand(c.Config(), "remove", conn.Accessory.Name)+" -y")
	}
	return out
}

// BootCommands start the added ones.
func (c *ConnectorChange) BootCommands() []string {
	var out []string
	for _, h := range c.Added() {
		out = append(out, AccessoryCommand(c.Config(), "boot", c.nameFor(h)))
	}
	return out
}

// nameFor is named the way the file names them: production calls
// kamal-blr-01's connector cloudflared-blr-01, so kamal-fra-01's is
// cloudflared-fra-01. Otherwise cloudflared-<first DNS label>. Unique either way.
func (c *ConnectorChange) nameFor(host string) string {
	label, model := LabelFor(host), LabelFor(c.template().Host)
	suffix := strings.TrimPrefix(c.template().Accessory.Name, "cloudflared-")
	dropped := ""
	if strings.HasSuffix(model, suffix) {
		dropped = strings.TrimSuffix(model, suffix)
	}
	base := "cloudflared-" + label
	if strings.HasPrefix(label, dropped) {
		base = "cloudflared-" + strings.TrimPrefix(label, dropped)
	}
	var taken []string
	removed := c.removedConnectors()
	for _, conn := range c.Tunnel.Connectors {
		if !slices.ContainsFunc(removed, func(r Connector) bool { return r.Accessory.Name == conn.Accessory.Name }) {
			taken = append(taken, conn.Accessory.Name)
		}
	}
	for _, h := range c.Added() {
		if h == host {
			break
		}
		taken = append(taken, c.nameFor(h))
	}
	if !slices.Contains(taken, base) {
		return base
	}
	for n := 2; ; n++ {
		if name := fmt.Sprintf("%s-%d", base, n); !slices.Contains(taken, name) {
			return name
		}
	}
}

// Title is the commit or pull request's title.
func (c *ConnectorChange) Title() string {
	var changes []string
	if a := c.Added(); len(a) > 0 {
		changes = append(changes, "add "+Sentence(a))
	}
	if r := c.Removed(); len(r) > 0 {
		changes = append(changes, "remove "+Sentence(r))
	}
	return fmt.Sprintf("feat(%s): %s as Cloudflare Tunnel connectors", c.Tunnel.Name(), strings.Join(changes, "; "))
}

// Body is the pull request's description, with what to do by hand.
func (c *ConnectorChange) Body(coverage []Coverage) string {
	var adds, removes []string
	for _, h := range c.Added() {
		adds = append(adds, "- Adds a connector on `"+h+"`")
	}
	for _, h := range c.Removed() {
		removes = append(removes, "- Removes the connector on `"+h+"`")
	}
	var steps []string
	if cmds := c.RemoveCommands(); len(cmds) > 0 {
		steps = append(steps, "Before merging, stop the dropped connectors (once merged, Kamal no longer knows them):\n\n```\n"+strings.Join(cmds, "\n")+"\n```")
	}
	if cmds := c.BootCommands(); len(cmds) > 0 {
		steps = append(steps, "After merging, start the new ones, with `"+c.Tunnel.SecretName+"` in the environment:\n\n```\n"+strings.Join(cmds, "\n")+"\n```")
	}
	var gaps []string
	for _, cv := range coverage {
		if cv.Partial() {
			gaps = append(gaps, fmt.Sprintf("%s (missing on %s)", appName(cv.App), strings.Join(cv.Missing, ", ")))
		}
	}
	if len(gaps) > 0 {
		steps = append(steps, "Cloudflare can send any routed hostname to any connector. Not on every connector's server yet: "+strings.Join(gaps, "; ")+".")
	}
	return fmt.Sprintf("Changes which servers run a connector of Cloudflare Tunnel %s, in `%s`. Proposed by Meridian.\n\n%s\n%s\n\n### By hand\n\n%s\n",
		c.Tunnel.Name(), c.Path(), strings.Join(adds, "\n"), strings.Join(removes, "\n"), strings.Join(steps, "\n\n"))
}

func appName(a db.App) string {
	if a.Destination == "" {
		return a.Service
	}
	return a.Service + " · " + a.Destination
}

// Problems are why the change can't be proposed, checked before Kamal sees
// it. Hosts arrive in the URL, and Kamal evaluates ERB, so anything that
// isn't plainly a host name is refused first.
func (c *ConnectorChange) Problems() []string {
	var out []string
	var bad []string
	for _, h := range c.Hosts {
		if !ingest.HostFormat.MatchString(h) {
			bad = append(bad, h)
		}
	}
	if len(bad) > 0 {
		out = append(out, "Not a server name: "+Sentence(bad))
	}
	if n := len(c.Tunnel.Configs()); n != 1 {
		out = append(out, fmt.Sprintf("Its connectors live in %d configs; edit them in Git", n))
	}
	names := map[string]int{}
	for _, conn := range c.Tunnel.Connectors {
		names[conn.Accessory.Name]++
	}
	for _, n := range names {
		if n > 1 {
			out = append(out, "A connector entry lists several hosts; edit it in Git")
			break
		}
	}
	if len(c.Hosts) == 0 {
		out = append(out, "Pick at least one server")
	}
	if !c.Changed() {
		out = append(out, "Pick servers to add or remove")
	}
	return out
}

// Content is the config with the connectors changed.
func (c *ConnectorChange) Content() string {
	return strings.Join(c.syncServerHosts(c.editAccessories(lines(c.Source))), "")
}

func lines(s string) []string {
	out := strings.SplitAfter(s, "\n")
	if len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

type entry struct {
	name            string
	first, key, end int
}

// entries are each entry under accessories:, from the comments just above
// its key to the next entry's.
func entries(ls []string) []entry {
	start := slices.IndexFunc(ls, func(l string) bool { return strings.TrimRight(l, "\r\n") == "accessories:" })
	if start < 0 {
		return nil
	}
	stop := len(ls)
	for i := start + 1; i < len(ls); i++ {
		if topLevel.MatchString(ls[i]) {
			stop = i
			break
		}
	}
	var out []entry
	for k := start + 1; k < stop; k++ {
		m := entryKey.FindStringSubmatch(ls[k])
		if m == nil {
			continue
		}
		first := k
		for first > start+1 && strings.HasPrefix(ls[first-1], "  #") {
			first--
		}
		out = append(out, entry{name: m[1], first: first, key: k})
	}
	for i := range out {
		if i+1 < len(out) {
			out[i].end = out[i+1].first
		} else {
			out[i].end = stop
		}
	}
	return out
}

func trim(block []string) []string {
	end := len(block)
	for end > 0 && strings.TrimSpace(block[end-1]) == "" {
		end--
	}
	return block[:end]
}

func tail(block []string) []string {
	start := len(block)
	for start > 0 && strings.TrimSpace(block[start-1]) == "" {
		start--
	}
	return block[start:]
}

func (c *ConnectorChange) editAccessories(ls []string) []string {
	found := entries(ls)
	byName := map[string]entry{}
	for _, e := range found {
		byName[e.name] = e
	}
	var connectors []string
	for _, conn := range c.Tunnel.Connectors {
		if _, ok := byName[conn.Accessory.Name]; ok && !slices.Contains(connectors, conn.Accessory.Name) {
			connectors = append(connectors, conn.Accessory.Name)
		}
	}
	if len(connectors) == 0 {
		return ls
	}
	var dropped []string
	for _, r := range c.removedConnectors() {
		dropped = append(dropped, r.Accessory.Name)
	}
	var keep []string
	for _, n := range connectors {
		if !slices.Contains(dropped, n) {
			keep = append(keep, n)
		}
	}
	anchor := connectors[0]
	if len(keep) > 0 {
		anchor = keep[len(keep)-1]
	}
	model, ok := byName[c.template().Accessory.Name]
	if !ok {
		return ls
	}
	core := trim(slices.Clone(ls[model.key:model.end]))
	var gap []string
	for _, n := range connectors {
		e := byName[n]
		if strings.TrimSpace(ls[e.end-1]) == "" {
			gap = []string{"\n"}
			break
		}
	}
	var fresh []string
	for _, h := range c.Added() {
		fresh = append(fresh, gap...)
		fresh = append(fresh, c.connectorLines(core, h)...)
	}
	var output []string
	for _, e := range found {
		block := ls[e.first:e.end]
		switch {
		case e.name == anchor:
			if slices.Contains(keep, e.name) {
				output = append(output, trim(slices.Clone(block))...)
				output = append(output, fresh...)
			} else {
				output = append(output, fresh[min(len(gap), len(fresh)):]...)
			}
			output = append(output, tail(block)...)
		case slices.Contains(dropped, e.name):
		default:
			output = append(output, block...)
		}
	}
	out := slices.Clone(ls[:found[0].first])
	out = append(out, output...)
	return append(out, ls[found[len(found)-1].end:]...)
}

func (c *ConnectorChange) connectorLines(core []string, host string) []string {
	text := strings.Join(core, "")
	text = entryKey.ReplaceAllLiteralString(text, "  "+c.nameFor(host)+":")
	hostLine := regexp.MustCompile(`(?m)^(\s+host:\s*)` + regexp.QuoteMeta(c.template().Host) + `(\s|$)`)
	text = hostLine.ReplaceAllString(text, "${1}"+host+"${2}")
	hostname := regexp.MustCompile(`(?m)^(\s+hostname:\s*)\S+`)
	text = hostname.ReplaceAllString(text, "${1}"+LabelFor(host))
	return lines(text)
}

// syncServerHosts: the primary role's hosts list follows: an added server is
// listed, and a dropped one leaves the list unless another accessory still
// runs there.
func (c *ConnectorChange) syncServerHosts(ls []string) []string {
	start := slices.IndexFunc(ls, func(l string) bool { return strings.TrimRight(l, "\r\n") == "servers:" })
	if start < 0 {
		return ls
	}
	stop := len(ls)
	for i := start + 1; i < len(ls); i++ {
		if topLevel.MatchString(ls[i]) {
			stop = i
			break
		}
	}
	var items []int
	for i := start + 1; i < stop; i++ {
		if listItem.MatchString(ls[i]) {
			items = append(items, i)
		}
	}
	if len(items) == 0 {
		return ls
	}
	listed := map[string]int{}
	for _, i := range items {
		if m := listHost.FindStringSubmatch(ls[i]); m != nil {
			listed[m[1]] = i
		}
	}
	var acc strings.Builder
	for _, e := range entries(ls) {
		acc.WriteString(strings.Join(ls[e.first:e.end], ""))
	}
	accessories := acc.String()
	var drop []int
	for _, h := range c.Removed() {
		i, ok := listed[h]
		if !ok {
			continue
		}
		still := regexp.MustCompile(`(host:\s*|-\s*)` + regexp.QuoteMeta(h) + `(\s|$)`)
		if !still.MatchString(accessories) {
			drop = append(drop, i)
		}
	}
	indent := indentRe.FindString(ls[items[len(items)-1]])
	var insert []string
	for _, h := range c.Added() {
		if _, ok := listed[h]; !ok {
			insert = append(insert, indent+"- "+h+"\n")
		}
	}
	at := items[len(items)-1] + 1
	out := slices.Clone(ls[:at])
	out = append(out, insert...)
	out = append(out, ls[at:]...)
	sort.Sort(sort.Reverse(sort.IntSlice(drop)))
	for _, i := range drop {
		if i >= at {
			i += len(insert)
		}
		out = append(out[:i], out[i+1:]...)
	}
	return out
}

// Sentence joins words: "a", "a and b", "a, b, and c".
func Sentence(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + ", and " + items[len(items)-1]
}
