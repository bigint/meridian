// The iptables rules written from an Isolation.

package network

import (
	"encoding/hex"
	"fmt"
	"maps"
	"net/netip"
	"slices"
	"strings"

	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

const (
	forwardChain  = "MERIDIAN-FORWARD"
	projectsChain = "MERIDIAN-PROJECTS"
	projectPrefix = "MERIDIAN-P-"
	arrivalsChain = "MERIDIAN-ARRIVALS"
	arrivalPrefix = "MERIDIAN-A-"
	claimedChain  = "MERIDIAN-CLAIMED"
	// In `mangle` PREROUTING: what reaches a server's own address.
	serversChain = "MERIDIAN-PREROUTING"
	// In `nat` POSTROUTING: what keeps a container's own address.
	keepChain = "MERIDIAN-POSTROUTING"
	// In `nat` PREROUTING: visitors' ports, sent to the proxy.
	publicChain = "MERIDIAN-PUBLIC"
)

// projectMembers is one project with a container here: who of it is here, and everyone of it.
type projectMembers struct {
	here     map[netip.Addr]struct{}
	everyone map[netip.Addr]struct{}
}

// rules is what `iptables-restore --noflush` reads, so no packet meets half the rules. stale are
// chains of projects no longer here, removed.
//
// The forwarding chain goes in `mangle` too: Tailscale and NetBird accept their interface's
// traffic at the top of `filter` FORWARD, before Docker's chain.
func (i Isolation) rules(stale []string) string {
	var others []string
	for _, subnet := range slices.Sorted(maps.Keys(i.Others)) {
		if ranged, ok := rangeOf(subnet); ok {
			others = append(others, ranged)
		}
	}
	forward := i.forwardRules(stale, others)
	lines := []string{"*mangle"}
	lines = append(lines, i.serversRules()...)
	lines = append(lines, forward...)
	lines = append(lines, "COMMIT")
	lines = append(lines, natRules(i.Interface, others, i.Public)...)
	lines = append(lines, "*filter")
	lines = append(lines, forward...)
	lines = append(lines, "COMMIT")
	return strings.Join(lines, "\n") + "\n"
}

func (i Isolation) forwardRules(stale []string, others []string) []string {
	all := proto.ContainerRange
	private := i.Interface
	projects := i.projects()
	names := slices.Sorted(maps.Keys(projects))
	declared := []string{forwardChain, projectsChain, arrivalsChain, claimedChain}
	declared = append(declared, names...)
	for _, name := range names {
		declared = append(declared, arrival(name))
	}
	declared = append(declared, stale...)
	var lines []string
	for _, name := range declared {
		lines = append(lines, fmt.Sprintf(":%s - [0:0]", name))
	}

	lines = append(lines, fmt.Sprintf("-A %s -d %s -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT", forwardChain, all))
	// Visitors, once the public chain sent them to the proxy, and only those.
	if p := i.Public; p != nil {
		for _, port := range publicPorts(*p) {
			lines = append(lines, fmt.Sprintf("-A %s -d %s/32 -p %s -m %s --dport %d -m conntrack --ctstate DNAT -j ACCEPT",
				forwardChain, p.Proxy, port.protocol, port.protocol, port.number))
		}
	}
	for _, proxy := range sortedAddrs(i.Proxies) {
		lines = append(lines, fmt.Sprintf("-A %s -s %s/32 -d %s -j ACCEPT", forwardChain, proxy, all))
		lines = append(lines, fmt.Sprintf("-A %s -s %s -d %s/32 -j ACCEPT", forwardChain, all, proxy))
	}
	// An edge's proxy fetches Let's Encrypt's challenges from Meridian, on its port alone, even on
	// the private network.
	for _, way := range i.proxiesToMeridian() {
		lines = append(lines, fmt.Sprintf("-A %s -s %s/32 -d %s/32 -p tcp -m tcp --dport %d -j ACCEPT",
			forwardChain, way.proxy, way.meridian.Addr(), way.meridian.Port()))
	}
	// From the private network: servers, their proxies, and other nodes' containers of the same
	// project. Nothing else.
	if private != nil {
		sources := append(sortedAddrs(i.Servers), sortedAddrs(i.Peers)...)
		for _, source := range sources {
			lines = append(lines, fmt.Sprintf("-A %s -s %s/32 -d %s -i %s -j ACCEPT", forwardChain, source, all, *private))
		}
		for _, subnet := range others {
			lines = append(lines, fmt.Sprintf("-A %s -s %s -d %s -i %s -j %s", forwardChain, subnet, all, *private, arrivalsChain))
		}
		lines = append(lines, fmt.Sprintf("-A %s -d %s -i %s -j DROP", forwardChain, all, *private))
	}
	lines = append(lines, fmt.Sprintf("-A %s -s %s -d %s -j %s", forwardChain, all, all, projectsChain))
	var dropped []string
	if i.Subnet != nil {
		if subnet, ok := rangeOf(*i.Subnet); ok {
			dropped = append(dropped, subnet)
		}
	}
	dropped = append(dropped, others...)
	for _, subnet := range dropped {
		lines = append(lines, fmt.Sprintf("-A %s -s %s -d %s -j DROP", forwardChain, all, subnet))
	}
	// Past its project and the proxy, an app opens nothing private: not the LAN, the private
	// network or cloud metadata. Replies to who reached it still go. By bridge, not source, which
	// can be forged.
	for _, privateRange := range privateRanges {
		lines = append(lines, fmt.Sprintf("-A %s -i %s -d %s -m conntrack ! --ctstate RELATED,ESTABLISHED -j DROP", forwardChain, Network, privateRange))
	}

	for _, name := range names {
		members := projects[name]
		arrivalName := arrival(name)
		for _, address := range sortedAddrs(members.here) {
			lines = append(lines, fmt.Sprintf("-A %s -s %s/32 -j %s", projectsChain, address, name))
			lines = append(lines, fmt.Sprintf("-A %s -d %s/32 -j %s", arrivalsChain, address, arrivalName))
		}
		for _, address := range sortedAddrs(members.everyone) {
			lines = append(lines, fmt.Sprintf("-A %s -d %s/32 -j ACCEPT", name, address))
		}
		for _, address := range sortedAddrs(members.everyone) {
			if _, here := members.here[address]; here {
				continue
			}
			lines = append(lines, fmt.Sprintf("-A %s -s %s/32 -j ACCEPT", arrivalName, address))
		}
		lines = append(lines, fmt.Sprintf("-A %s -j %s", arrivalName, claimedChain))
	}
	// A container another node started since Meridian last said is let in.
	claimed := map[netip.Addr]struct{}{}
	for _, addresses := range i.Remote {
		for address := range addresses {
			claimed[address] = struct{}{}
		}
	}
	for _, address := range sortedAddrs(claimed) {
		lines = append(lines, fmt.Sprintf("-A %s -s %s/32 -j DROP", claimedChain, address))
	}
	lines = append(lines, fmt.Sprintf("-A %s -j ACCEPT", claimedChain))
	for _, name := range stale {
		lines = append(lines, "-X "+name)
	}
	return lines
}

// serversRules lets only servers reach the registry, and containers reach no server's address.
// Before Docker's DNAT, so a published port is caught too.
func (i Isolation) serversRules() []string {
	all := proto.ContainerRange
	private := i.Interface
	lines := []string{fmt.Sprintf(":%s - [0:0]", serversChain)}
	servers := sortedAddrs(i.Servers)
	if private != nil {
		for _, server := range servers {
			lines = append(lines, fmt.Sprintf("-A %s -s %s/32 -i %s -j RETURN", serversChain, server, *private))
		}
	}
	// Meridian's address is a server's too: an edge's proxy still reaches it, on its port alone.
	for _, way := range i.proxiesToMeridian() {
		lines = append(lines, fmt.Sprintf("-A %s -s %s/32 -d %s/32 -p tcp -m tcp --dport %d -j RETURN",
			serversChain, way.proxy, way.meridian.Addr(), way.meridian.Port()))
	}
	for _, server := range servers {
		lines = append(lines, fmt.Sprintf("-A %s -d %s/32 -p tcp -m tcp --dport %d -j DROP", serversChain, server, proto.RegistryPort))
		lines = append(lines, fmt.Sprintf("-A %s -s %s -d %s/32 -m conntrack ! --ctstate RELATED,ESTABLISHED -j DROP", serversChain, all, server))
	}
	return lines
}

// stale is the project chains in `iptables -S`'s listing that no project here has any more.
func (i Isolation) stale(listed string) []string {
	wanted := i.projects()
	var stale []string
	for _, line := range strings.Split(listed, "\n") {
		name, ok := strings.CutPrefix(line, "-N ")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		gone := false
		if hexID, isArrival := strings.CutPrefix(name, arrivalPrefix); isArrival {
			_, kept := wanted[projectPrefix+hexID]
			gone = !kept
		} else {
			_, kept := wanted[name]
			gone = strings.HasPrefix(name, projectPrefix) && !kept
		}
		if gone && chainName(name) {
			stale = append(stale, name)
		}
	}
	return stale
}

// chainName is a name of letters, digits and dashes only.
func chainName(name string) bool {
	for _, c := range name {
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		digit := c >= '0' && c <= '9'
		if !letter && !digit && c != '-' {
			return false
		}
	}
	return true
}

// projects is each project with a container here, by chain.
func (i Isolation) projects() map[string]projectMembers {
	projects := map[string]projectMembers{}
	for address, project := range i.Local {
		name := chain(project)
		members, ok := projects[name]
		if !ok {
			members = projectMembers{
				here:     map[netip.Addr]struct{}{},
				everyone: maps.Clone(i.Remote[project]),
			}
			if members.everyone == nil {
				members.everyone = map[netip.Addr]struct{}{}
			}
			projects[name] = members
		}
		members.here[address] = struct{}{}
		members.everyone[address] = struct{}{}
	}
	return projects
}

// chain is named from the half of the id that is all chance: iptables takes a name of 28
// characters.
func chain(project uuid.UUID) string {
	return projectPrefix + hex.EncodeToString(project[8:])
}

func arrival(project string) string {
	return arrivalPrefix + strings.TrimPrefix(project, projectPrefix)
}

// natRules keeps a container's own address to other nodes' containers, which check the sender's
// own address: no masquerade. On an edge, visitors' ports go to the proxy.
func natRules(private *string, others []string, public *Public) []string {
	all := proto.ContainerRange
	lines := []string{"*nat", fmt.Sprintf(":%s - [0:0]", keepChain), fmt.Sprintf(":%s - [0:0]", publicChain)}
	if private != nil {
		for _, subnet := range others {
			lines = append(lines, fmt.Sprintf("-A %s -s %s -d %s -o %s -j ACCEPT", keepChain, all, subnet, *private))
		}
	}
	lines = append(lines, publicRules(private, public)...)
	lines = append(lines, "COMMIT")
	return lines
}

type port struct {
	protocol string
	number   int
}

func publicPorts(p Public) []port {
	ports := []port{{"tcp", 80}, {"tcp", 443}}
	if p.DNS {
		ports = append(ports, port{"udp", 53}, port{"tcp", 53})
	}
	return ports
}

// publicRules sends visitors' ports on this server's own addresses to the proxy. Never what comes
// from containers, builds or the private network: containers' DNS goes to the gateway on port 53.
func publicRules(private *string, public *Public) []string {
	if public == nil {
		return nil
	}
	skipped := []string{"lo", Network, buildBridge, "docker0", "br-+"}
	if private != nil {
		skipped = append(skipped, *private)
	}
	lines := []string{}
	for _, name := range skipped {
		lines = append(lines, fmt.Sprintf("-A %s -i %s -j RETURN", publicChain, name))
	}
	for _, port := range publicPorts(*public) {
		lines = append(lines, fmt.Sprintf("-A %s -p %s -m addrtype --dst-type LOCAL -m %s --dport %d -j DNAT --to-destination %s",
			publicChain, port.protocol, port.protocol, port.number, public.Proxy))
	}
	return lines
}

// rangeOf writes the subnet out again from its parts, so nothing but a range reaches a rule.
func rangeOf(subnet string) (string, bool) {
	prefix, err := netip.ParsePrefix(subnet)
	if err != nil || !prefix.Addr().Is4() {
		return "", false
	}
	return prefix.String(), true
}

// sortedAddrs is the set in order, so the rules come out the same each time.
func sortedAddrs(set map[netip.Addr]struct{}) []netip.Addr {
	return slices.SortedFunc(maps.Keys(set), netip.Addr.Compare)
}

// toMeridian is one proxy's way to Meridian, to fetch Let's Encrypt's challenges.
type toMeridian struct {
	proxy    netip.Addr
	meridian netip.AddrPort
}

// proxiesToMeridian is every proxy's way to each of Meridian's IPv4 addresses, on an edge only.
func (i Isolation) proxiesToMeridian() []toMeridian {
	p := i.Public
	if p == nil {
		return nil
	}
	var ways []toMeridian
	for _, proxy := range sortedAddrs(i.Proxies) {
		for _, meridian := range p.Meridian {
			if meridian.Addr().Is4() {
				ways = append(ways, toMeridian{proxy: proxy, meridian: meridian})
			}
		}
	}
	return ways
}
