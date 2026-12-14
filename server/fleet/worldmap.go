package fleet

// Reads servers only, never services, so it stays the same size however many services run.

import (
	"cmp"
	"math"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/placement"
	"github.com/bigint/meridian/server/regions"
)

// Servers this close together are one site.
const mergeWithinKm = 60.0

// Site is servers close enough to show as one place.
type Site struct {
	Key     uuid.UUID
	Lat     float64
	Lng     float64
	Servers []*Host
}

// Stale says whether no server of the site reports.
func (s *Site) Stale() bool {
	return !slices.ContainsFunc(s.Servers, func(h *Host) bool { return h.Reporting && !h.Stale })
}

func (s *Site) labelValue(key string) string {
	return s.mostCommon(func(h *Host) string { return h.label(key) })
}

func (s *Site) regionValue() string {
	return s.mostCommon(func(h *Host) string { return h.Region() })
}

func (s *Site) mostCommon(of func(*Host) string) string {
	type count struct {
		value string
		n     int
	}
	var counts []count
	for _, host := range s.Servers {
		value := of(host)
		if value == "" {
			continue
		}
		at := slices.IndexFunc(counts, func(c count) bool { return c.value == value })
		if at >= 0 {
			counts[at].n++
		} else {
			counts = append(counts, count{value: value, n: 1})
		}
	}
	best := count{}
	for _, c := range counts {
		if c.n > best.n {
			best = c
		}
	}
	return best.value
}

// Name is never a server's name: a place is not one server.
func (s *Site) Name() string {
	if city := s.labelValue("city"); city != "" {
		return city
	}
	if region, ok := regions.Get(s.regionValue()); ok {
		return region.City
	}
	return ""
}

// Radius is the size of the site's dot.
func (s *Site) Radius() float64 {
	n := float64(len(s.Servers))
	return round1(4.5 + math.Sqrt(n)*1.6)
}

// WorldMap is the servers as sites, and those with no location.
type WorldMap struct {
	sites     []*Site
	Unlocated []*Host
}

// NewWorldMap groups the servers into sites.
func NewWorldMap(servers map[uuid.UUID]Host) WorldMap {
	hosts := make([]*Host, 0, len(servers))
	for _, host := range servers {
		hosts = append(hosts, &host)
	}
	slices.SortFunc(hosts, func(a, b *Host) int { return placement.CompareUUID(a.ID(), b.ID()) })

	var sites []*Site
	var unlocated []*Host
	for _, host := range hosts {
		if host.Server.Latitude == nil || host.Server.Longitude == nil {
			unlocated = append(unlocated, host)
			continue
		}
		lat, lng := *host.Server.Latitude, *host.Server.Longitude
		at := slices.IndexFunc(sites, func(site *Site) bool {
			first := site.Servers[0].Server
			if first.Latitude == nil || first.Longitude == nil {
				return false
			}
			return regions.DistanceKm(*first.Latitude, *first.Longitude, lat, lng) <= mergeWithinKm
		})
		if at >= 0 {
			sites[at].Servers = append(sites[at].Servers, host)
			continue
		}
		sites = append(sites, &Site{
			Key:     host.ID(),
			Lat:     lat,
			Lng:     lng,
			Servers: []*Host{host},
		})
	}
	slices.SortStableFunc(unlocated, func(a, b *Host) int { return strings.Compare(a.Name(), b.Name()) })
	return WorldMap{sites: sites, Unlocated: unlocated}
}

// Places is the sites, stale ones first, then by name.
func (m WorldMap) Places() []*Site {
	out := slices.Clone(m.sites)
	slices.SortStableFunc(out, func(a, b *Site) int {
		// Stale ones first.
		return cmp.Or(compareBool(b.Stale(), a.Stale()), strings.Compare(a.Name(), b.Name()))
	})
	return out
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case !a:
		return -1
	default:
		return 1
	}
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}
