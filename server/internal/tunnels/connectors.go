package tunnels

import (
	"fmt"
	"github.com/bigint/meridian/server/internal/words"
	"regexp"
	"slices"
	"strings"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/server/internal/ingest"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/templates"
)

var (
	entryKey = regexp.MustCompile(`\A  ([\w.-]+):`) // a key directly under accessories:
	topLevel = regexp.MustCompile(`\A[^\s#]`)
)

// ConnectorChange changes which servers run a tunnel's connectors, in the
// connector config's own text. An added server gets a connector entry of its
// own, as the edge config writes one, with the image of the connectors already
// there; a dropped server loses its entry and the comments just above it.
// Every other line stays as it was. Source is the config as it is on the
// default branch now.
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

// RemoveCommands stop the dropped connectors: Kaji forgets one once its entry is gone.
// A nodes project has none: its nodes stop and start connectors themselves.
func (c *ConnectorChange) RemoveCommands() []string {
	if Nodes(c.Tunnel.Project) {
		return nil
	}
	var out []string
	for _, conn := range c.removedConnectors() {
		out = append(out, AccessoryCommand(c.Config(), "down", conn.Accessory.Name))
	}
	return out
}

// BootCommands start the added ones.
func (c *ConnectorChange) BootCommands() []string {
	if Nodes(c.Tunnel.Project) {
		return nil
	}
	var out []string
	for _, h := range c.Added() {
		out = append(out, AccessoryCommand(c.Config(), "up", c.nameFor(h)))
	}
	return out
}

// nameFor is named the way the file names them: production calls
// node-blr-01's connector cloudflared-blr-01, so node-fra-01's is
// cloudflared-fra-01. Otherwise cloudflared-<first DNS label>. Unique either
// way, and a name Kaji takes.
func (c *ConnectorChange) nameFor(host string) string {
	label, model := LabelFor(host), LabelFor(c.template().Host)
	suffix := strings.TrimPrefix(c.template().Accessory.Name, "cloudflared-")
	dropped := ""
	if strings.HasSuffix(model, suffix) {
		dropped = strings.TrimSuffix(model, suffix)
	}
	label = strings.TrimPrefix(label, dropped)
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
	return connectorName(label, taken)
}

// Title is the commit or pull request's title.
func (c *ConnectorChange) Title() string {
	if slices.Contains(c.Hosts, appconfig.AllNodes) {
		return fmt.Sprintf("feat(%s): one Cloudflare Tunnel connector on every node", c.Tunnel.Name())
	}
	var changes []string
	if a := c.Added(); len(a) > 0 {
		changes = append(changes, "add "+words.Sentence(a))
	}
	if r := c.Removed(); len(r) > 0 {
		changes = append(changes, "remove "+words.Sentence(r))
	}
	return fmt.Sprintf("feat(%s): %s as Cloudflare Tunnel connectors", c.Tunnel.Name(), strings.Join(changes, "; "))
}

// Body is the pull request's description, with what to do by hand.
func (c *ConnectorChange) Body(coverage []Coverage) string {
	var adds, removes []string
	for _, h := range c.Added() {
		if h == appconfig.AllNodes {
			adds = append(adds, "- Adds one connector on every node, which each node starts once its apps are running")
			continue
		}
		adds = append(adds, "- Adds a connector on `"+h+"`")
	}
	for _, h := range c.Removed() {
		removes = append(removes, "- Removes the connector on `"+h+"`")
	}
	var steps []string
	if cmds := c.RemoveCommands(); len(cmds) > 0 {
		steps = append(steps, "Before merging, stop the dropped connectors (once merged, Kaji no longer knows them):\n\n```\n"+strings.Join(cmds, "\n")+"\n```")
	}
	if cmds := c.BootCommands(); len(cmds) > 0 {
		steps = append(steps, "After merging, start the new ones, with `"+c.Tunnel.SecretName+"` in the environment:\n\n```\n"+strings.Join(cmds, "\n")+"\n```")
	}
	var gaps []string
	for _, cv := range coverage {
		if cv.Partial() {
			gaps = append(gaps, fmt.Sprintf("%s (missing on %s)", words.AppName(cv.App.Service, cv.App.Destination), strings.Join(cv.Missing, ", ")))
		}
	}
	if len(gaps) > 0 {
		steps = append(steps, "Cloudflare can send any routed hostname to any connector. Not on every connector's server yet: "+strings.Join(gaps, "; ")+".")
	}
	byHand := ""
	if len(steps) > 0 || !Nodes(c.Tunnel.Project) {
		byHand = "\n### By hand\n\n" + strings.Join(steps, "\n\n") + "\n"
	}
	return fmt.Sprintf("Changes which servers run a connector of Cloudflare Tunnel %s, in `%s`. Proposed by Meridian.\n\n%s\n%s\n%s",
		c.Tunnel.Name(), c.Path(), strings.Join(adds, "\n"), strings.Join(removes, "\n"), byHand)
}

// Problems are why the change can't be proposed, checked before the config
// is. Hosts arrive in the URL and go into YAML, so anything that isn't
// plainly a host name is refused first.
func (c *ConnectorChange) Problems() []string {
	var out []string
	var bad []string
	for _, h := range c.Hosts {
		if !ingest.HostFormat.MatchString(h) && (h != appconfig.AllNodes || !Nodes(c.Tunnel.Project)) {
			bad = append(bad, h)
		}
	}
	if len(bad) > 0 {
		out = append(out, "Not a server name: "+words.Sentence(bad))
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
	out := strings.Join(c.editAccessories(lines(c.Source)), "")
	if Nodes(c.Tunnel.Project) && slices.Contains(c.Hosts, appconfig.AllNodes) {
		out = nodesHeader(out)
	}
	return out
}

// nodesHeader is text with the leading comment block Meridian generated for
// connectors on named servers, which says to start each by hand, replaced by
// the one it writes for a connector on every node. A block someone wrote or
// edited stays as it is.
func nodesHeader(text string) string {
	ls := lines(text)
	n := 0
	for n < len(ls) && strings.HasPrefix(ls[n], "#") {
		n++
	}
	m := perServerHeader.FindStringSubmatch(strings.Join(ls[:n], ""))
	if m == nil {
		return text
	}
	header := strings.NewReplacer("%{tunnel}", m[1], "%{secret}", m[2]).Replace(templateHeader("kaji/edge-nodes.yml"))
	return header + strings.Join(ls[n:], "")
}

// templateHeader is the comment block a Kaji config template starts with,
// as rendered: every line before its app: key.
func templateHeader(name string) string {
	t := templates.Read(name)
	return t[:strings.Index(t, "\napp: ")+1]
}

// perServerHeader matches the whole comment block edge.yml renders for
// connectors on named servers, capturing its tunnel and secret.
var perServerHeader = regexp.MustCompile(`\A` + strings.NewReplacer(
	regexp.QuoteMeta("%{tunnel}"), `([^\n]*)`,
	regexp.QuoteMeta("%{secret}"), `([^\n]*)`,
).Replace(regexp.QuoteMeta(templateHeader("kaji/edge.yml"))) + `\z`)

func lines(s string) []string {
	out := strings.SplitAfter(s, "\n")
	if len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

type entry struct {
	name       string
	first, end int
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
		out = append(out, entry{name: m[1], first: first})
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
	if _, ok := byName[c.template().Accessory.Name]; !ok {
		return ls
	}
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
		fresh = append(fresh, c.connectorLines(h)...)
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

// connectorLines are a connector's entry for host: the edge config's block,
// running the image and reading the token the tunnel's connectors already do.
func (c *ConnectorChange) connectorLines(host string) []string {
	image := c.template().Accessory.Image
	if image == "" {
		image = ConnectorImage
	}
	return lines(connectorBlock(c.nameFor(host), host, image, c.Tunnel.SecretName))
}
