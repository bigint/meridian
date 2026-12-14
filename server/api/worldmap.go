package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/fleet"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/presence"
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
	values := r.URL.Query()
	params := model.GetMapParams{
		Region:   values.Get("region"),
		Provider: values.Get("provider"),
		Role:     values.Get("role"),
	}
	filters := fleet.Filters{Labels: labelFilters(params.Region, params.Provider, params.Role)}
	ctx := r.Context()
	db, err := s.Store.Read().Begin(ctx)
	if err != nil {
		return err
	}
	defer db.Rollback(context.Background())
	servers, labelValues, err := fleet.Hosts(ctx, db, presence.Default, filters, store.Now())
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	var (
		locationName        *string
		latitude, longitude *float64
	)
	err = db.QueryRow(ctx, "SELECT location_name, latitude, longitude FROM account WHERE id = 1").
		Scan(&locationName, &latitude, &longitude)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	_ = db.Rollback(context.Background())

	var hub *model.MapHub
	if latitude != nil && longitude != nil {
		name := defaultHubName
		if locationName != nil {
			if trimmed := strings.TrimSpace(*locationName); trimmed != "" {
				name = trimmed
			}
		}
		hub = &model.MapHub{Lat: *latitude, Lng: *longitude, Name: name}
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
