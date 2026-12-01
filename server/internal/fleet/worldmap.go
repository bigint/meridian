package fleet

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
)

// The world map's geometry, as the Rails WorldMap drew it: equirectangular,
// cropped to inhabited latitudes, so a point is two lines of arithmetic.
const (
	MapWidth      = 1000.0
	mapNorth      = 84.0
	mapSouth      = -58.0
	mergeWithinKM = 60.0 // one metro area
	earthRadiusKM = 6371.0
	charWidth     = 6.2
	labelHeight   = 11.0
	HubRadius     = 6.0
)

// MapHeight is the map's height in its own units.
var MapHeight = math.Round(MapWidth*(mapNorth-mapSouth)/360.0*10) / 10

func round1(v float64) float64 { return math.Round(v*10) / 10 }

// MapPoint places a latitude and longitude on the map.
func MapPoint(lat, lng float64) (x, y float64) {
	x = (lng + 180.0) / 360.0 * MapWidth
	y = (mapNorth - min(max(lat, mapSouth), mapNorth)) / (mapNorth - mapSouth) * MapHeight
	return round1(x), round1(y)
}

func distanceKM(lat1, lng1, lat2, lng2 float64) float64 {
	p1, p2 := lat1*math.Pi/180, lat2*math.Pi/180
	dlat, dlng := p2-p1, (lng2-lng1)*math.Pi/180
	h := math.Pow(math.Sin(dlat/2), 2) + math.Cos(p1)*math.Cos(p2)*math.Pow(math.Sin(dlng/2), 2)
	return 2 * earthRadiusKM * math.Asin(math.Sqrt(min(max(h, 0), 1)))
}

// Arc is a gentle arc between two points as an SVG path. Links bow towards
// the pole and flows towards the equator, so the two never sit on each other.
func Arc(x1, y1, x2, y2, bend float64) string {
	lift := math.Hypot(x2-x1, y2-y1) * bend
	return fmt.Sprintf("M%s %s Q%s %s %s %s", num(x1), num(y1), num(round1((x1+x2)/2)), num(round1((y1+y2)/2-lift)), num(x2), num(y2))
}

func num(v float64) string {
	if v == math.Trunc(v) {
		return fmt.Sprintf("%.1f", v)
	}
	return strings.TrimRight(fmt.Sprintf("%.4f", v), "0")
}

// Site is located servers within one metro area.
type Site struct {
	Key       int64 // its first server's id
	X, Y      float64
	Servers   []*Server
	Cells     []*Cell
	Deploying bool
}

// State is the worst of its cells, else in sync when any server reports.
func (s *Site) State() string {
	var states []string
	for _, c := range s.Cells {
		states = append(states, c.State)
	}
	if w := Worst(states); w != "" {
		return w
	}
	for _, srv := range s.Servers {
		if srv.Reporting {
			return InSync
		}
	}
	return Unknown
}

// Stale: no server there is reporting fresh.
func (s *Site) Stale() bool {
	for _, srv := range s.Servers {
		if srv.Reporting && !srv.Stale {
			return false
		}
	}
	return true
}

// LabelValue is the value most of its servers have for a label.
func (s *Site) LabelValue(key string) string {
	counts := map[string]int{}
	var order []string
	for _, srv := range s.Servers {
		if v := srv.Label(key); v != "" {
			if counts[v] == 0 {
				order = append(order, v)
			}
			counts[v]++
		}
	}
	best := ""
	for _, v := range order {
		if counts[v] > counts[best] {
			best = v
		}
	}
	return best
}

// Name: a city label reads best; otherwise the most common region, then a server.
func (s *Site) Name() string {
	if c := s.LabelValue("city"); c != "" {
		return c
	}
	if r := s.LabelValue("region"); r != "" {
		return r
	}
	return s.Servers[0].ShortName()
}

// Radius grows with the servers at the site.
func (s *Site) Radius() float64 { return round1(4.5 + math.Sqrt(float64(len(s.Servers)))*1.6) }

// Link joins two sites that run the same apps.
type Link struct {
	From, To *Site
	Apps     []*App
}

// MapLabel is where a name goes, and the leader line when it moved off its dot.
type MapLabel struct {
	Text   string
	X, Y   float64
	Anchor string
	Leader []float64 // x, y; nil when beside the dot
	box    [4]float64
}

// WorldMap is the board's servers placed on the world.
type WorldMap struct {
	Board     *Board
	Sites     []*Site
	Links     []Link
	Unlocated []*Server
	siteOf    map[int64]*Site
}

// NewWorldMap groups the board's located servers into sites and links them.
func NewWorldMap(b *Board) *WorldMap {
	m := &WorldMap{Board: b, siteOf: map[int64]*Site{}}
	var servers []*Server
	for _, s := range b.Servers {
		servers = append(servers, s)
	}
	sort.Slice(servers, func(i, j int) bool { return servers[i].ID < servers[j].ID })
	cellsOf := map[int64][]*Cell{}
	for _, c := range b.all {
		cellsOf[c.Server.ID] = append(cellsOf[c.Server.ID], c)
	}
	for _, s := range servers {
		if !s.Latitude.Valid || !s.Longitude.Valid {
			m.Unlocated = append(m.Unlocated, s)
			continue
		}
		var site *Site
		for _, g := range m.Sites {
			first := g.Servers[0]
			if distanceKM(first.Latitude.Float64, first.Longitude.Float64, s.Latitude.Float64, s.Longitude.Float64) <= mergeWithinKM {
				site = g
				break
			}
		}
		if site == nil {
			x, y := MapPoint(s.Latitude.Float64, s.Longitude.Float64)
			site = &Site{Key: s.ID, X: x, Y: y}
			m.Sites = append(m.Sites, site)
		}
		site.Servers = append(site.Servers, s)
		site.Cells = append(site.Cells, cellsOf[s.ID]...)
		m.siteOf[s.ID] = site
	}
	sort.SliceStable(m.Unlocated, func(i, j int) bool { return m.Unlocated[i].Name < m.Unlocated[j].Name })

	// Deploys going out: the sites of every server their apps are on.
	for _, c := range b.all {
		if b.Deploying[c.App.ID] {
			if site := m.siteOf[c.Server.ID]; site != nil {
				site.Deploying = true
			}
		}
	}

	// One link per pair of sites that share apps. Each app joins its sites
	// in a chain from west to east, so a twenty-site app draws nineteen lines.
	type pair struct{ a, b int64 }
	byApp := map[int64][]*Site{}
	var appOrder []int64
	for _, c := range b.all {
		if c.State == Stray {
			continue
		}
		site := m.siteOf[c.Server.ID]
		if site == nil {
			continue
		}
		if _, ok := byApp[c.App.ID]; !ok {
			appOrder = append(appOrder, c.App.ID)
		}
		if !slices.Contains(byApp[c.App.ID], site) {
			byApp[c.App.ID] = append(byApp[c.App.ID], site)
		}
	}
	links := map[pair]*Link{}
	var linkOrder []pair
	for _, id := range appOrder {
		sites := byApp[id]
		sort.SliceStable(sites, func(i, j int) bool { return sites[i].X < sites[j].X })
		for i := 0; i+1 < len(sites); i++ {
			a, c := sites[i], sites[i+1]
			if a.Key > c.Key {
				a, c = c, a
			}
			k := pair{a.Key, c.Key}
			l, ok := links[k]
			if !ok {
				l = &Link{From: a, To: c}
				links[k] = l
				linkOrder = append(linkOrder, k)
			}
			if !slices.Contains(l.Apps, b.Apps[id]) {
				l.Apps = append(l.Apps, b.Apps[id])
			}
		}
	}
	for _, k := range linkOrder {
		m.Links = append(m.Links, *links[k])
	}
	return m
}

// SiteOf is the site a server is in, or nil.
func (m *WorldMap) SiteOf(serverID int64) *Site { return m.siteOf[serverID] }

// Places are every site, those that need attention first, then those being
// deployed to, then by name.
func (m *WorldMap) Places() []*Site {
	out := slices.Clone(m.Sites)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if ra, rb := attentionRank(a.State()), attentionRank(b.State()); ra != rb {
			return ra < rb
		}
		if a.Deploying != b.Deploying {
			return a.Deploying
		}
		return a.Name() < b.Name()
	})
	return out
}

// Labels places the names of the sites that need attention or are being
// deployed to, and the hub's, where they overlap no other name and no dot.
// Bigger places choose first; each tries beside its dot, then further out
// with a leader line, and keeps its first spot if nothing is free.
func (m *WorldMap) Labels(hub *[2]float64, hubName string) (map[int64]MapLabel, *MapLabel) {
	var dots [][4]float64
	for _, s := range m.Sites {
		dots = append(dots, boxAround(s.X, s.Y, s.Radius()))
	}
	if hub != nil {
		dots = append(dots, boxAround(hub[0], hub[1], HubRadius))
	}
	type item struct {
		key     int64
		x, y, r float64
		text    string
		size    int
		isHub   bool
	}
	var items []item
	for _, s := range m.Sites {
		if slices.Contains(Attention, s.State()) || s.Deploying {
			items = append(items, item{key: s.Key, x: s.X, y: s.Y, r: s.Radius(), text: s.Name(), size: len(s.Servers)})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].size != items[j].size {
			return items[i].size > items[j].size
		}
		return items[i].key < items[j].key
	})
	if hub != nil {
		items = append([]item{{x: hub[0], y: hub[1], r: HubRadius, text: hubName, isHub: true}}, items...)
	}
	var taken [][4]float64
	placed := map[int64]MapLabel{}
	var hubLabel *MapLabel
	for _, it := range items {
		own := boxAround(it.x, it.y, it.r)
		candidates := labelPositions(it.text, it.x, it.y, it.r)
		choice := candidates[0]
		for _, c := range candidates {
			free := true
			for _, b := range taken {
				if overlap(c.box, b) {
					free = false
				}
			}
			for _, b := range dots {
				if b != own && overlap(c.box, b) {
					free = false
				}
			}
			if free {
				choice = c
				break
			}
		}
		taken = append(taken, choice.box)
		if it.isHub {
			l := choice
			hubLabel = &l
		} else {
			placed[it.key] = choice
		}
	}
	return placed, hubLabel
}

func boxAround(x, y, r float64) [4]float64 { return [4]float64{x - r, y - r, x + r, y + r} }

func overlap(a, b [4]float64) bool {
	return a[0] < b[2] && b[0] < a[2] && a[1] < b[3] && b[1] < a[3]
}

func labelPositions(text string, x, y, r float64) []MapLabel {
	w, h, gap := float64(len([]rune(text)))*charWidth, labelHeight, 3.0
	out := []MapLabel{
		buildLabel(text, x, y-r-gap-h/2, "middle", w, h, nil),
		buildLabel(text, x, y+r+gap+h/2, "middle", w, h, nil),
		buildLabel(text, x+r+gap, y, "start", w, h, nil),
		buildLabel(text, x-r-gap, y, "end", w, h, nil),
	}
	dirs := [][2]float64{{0, -1}, {0, 1}, {1, 0}, {-1, 0}, {1, -1}, {-1, -1}, {1, 1}, {-1, 1}}
	for _, d := range dirs {
		for _, distance := range []float64{18, 30} {
			cx, cy := x+d[0]*(r+distance), y+d[1]*(r+distance*0.6)
			anchor := "middle"
			if d[0] > 0 {
				anchor = "start"
			} else if d[0] < 0 {
				anchor = "end"
			}
			out = append(out, buildLabel(text, cx, cy, anchor, w, h, []float64{round1(x + d[0]*r*0.7), round1(y + d[1]*r*0.7)}))
		}
	}
	return out
}

func buildLabel(text string, cx, cy float64, anchor string, w, h float64, leader []float64) MapLabel {
	left := cx - w/2
	switch anchor {
	case "start":
		left = cx
	case "end":
		left = cx - w
	}
	return MapLabel{Text: text, X: round1(cx), Y: round1(cy), Anchor: anchor, Leader: leader, box: [4]float64{left, cy - h/2, left + w, cy + h/2}}
}
