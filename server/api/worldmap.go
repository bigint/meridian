package api

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"github.com/bigint/meridian/server/fleet"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/store"
)

const defaultHubName = "Meridian"

func (s *AppState) worldmapRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/map", Handler: s.handleMapGet},
	}
}

// handleMapGet is the servers on a world map, from what Meridian already knows.
func (s *AppState) handleMapGet(w http.ResponseWriter, r *http.Request) error {
	// The query's names are the labels' own: a blank or missing one is no filter.
	values := r.URL.Query()
	labels := map[string]string{}
	for _, key := range fleet.Labels {
		labels[key] = values.Get(key)
	}
	filters := fleet.Filters{Labels: labels}
	ctx := r.Context()
	db, err := s.Store.Read().Begin(ctx)
	if err != nil {
		return err
	}
	defer db.Rollback(context.Background())
	servers, labelValues, err := fleet.Hosts(ctx, db, filters, store.Now())
	if err != nil {
		return err
	}
	loc, err := loadHubLocation(ctx, db)
	if err != nil {
		return err
	}
	_ = db.Rollback(context.Background())

	var hub *model.MapHub
	if loc.Latitude != nil && loc.Longitude != nil {
		name := defaultHubName
		if loc.LocationName != nil {
			name = *loc.LocationName
		}
		hub = &model.MapHub{Lat: *loc.Latitude, Lng: *loc.Longitude, Name: name}
	}

	world := fleet.NewWorldMap(servers)
	places := world.Places()
	flows := []model.MapPath{}
	if hub != nil {
		for _, site := range places {
			flows = append(flows, reportFlow(site))
		}
	}
	sites := make([]model.MapSite, 0, len(places))
	for _, site := range places {
		sites = append(sites, siteJSON(site))
	}
	unlocated := make([]string, 0, len(world.Unlocated))
	for _, host := range world.Unlocated {
		unlocated = append(unlocated, host.Server.ShortName())
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.WorldMap{
		Sites:       sites,
		Flows:       flows,
		Hub:         hub,
		Unlocated:   unlocated,
		LabelValues: labelValues,
	})
}

// reportFlow is live while any agent reports fresh.
func reportFlow(site *fleet.Site) model.MapPath {
	return model.MapPath{Site: site.Key, Live: !site.Stale()}
}

func siteJSON(site *fleet.Site) model.MapSite {
	regions := []string{}
	for _, host := range site.Servers {
		region := host.Region()
		if region != "" && !slices.Contains(regions, region) {
			regions = append(regions, region)
		}
	}
	servers := make([]model.NamedRef, 0, len(site.Servers))
	for _, host := range site.Servers {
		servers = append(servers, model.NamedRef{ID: host.ID(), Name: host.Name()})
	}
	return model.MapSite{
		Key:     site.Key,
		Lat:     site.Lat,
		Lng:     site.Lng,
		Radius:  site.Radius(),
		Name:    site.Name(),
		Stale:   site.Stale(),
		Regions: strings.Join(regions, ", "),
		Href:    sitePath(site),
		Servers: servers,
	}
}

// sitePath: a site links to its one server, else the overview.
func sitePath(site *fleet.Site) string {
	if len(site.Servers) == 1 {
		return "/servers/" + site.Servers[0].ID().String()
	}
	return "/"
}
