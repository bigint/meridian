package api

import (
	"net/http"

	"github.com/bigint/meridian/server/httpapi"
)

func (s *AppState) logsRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "GET /api/services/{id}/logs", Handler: s.handleServiceLogs},
		{Pattern: "GET /api/services/{id}/logs/containers", Handler: s.handleServiceLogContainers},
		{Pattern: "GET /api/placements/{id}/logs", Handler: s.handlePlacementLogs},
		{Pattern: "GET /api/traffic", Handler: s.handleFleetTraffic},
	}
}

// handleServiceLogs is a service's logs, merged across every server it runs on.
func (s *AppState) handleServiceLogs(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	view, err := s.Viewers.ServiceLogs(r.Context(), me.User.ID, id)
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	if view == nil {
		return httpapi.ErrNotFound("service")
	}
	return httpapi.WriteJSON(w, http.StatusOK, view)
}

// handleServiceLogContainers is the containers a service's logs page streams now.
func (s *AppState) handleServiceLogContainers(w http.ResponseWriter, r *http.Request) error {
	if _, err := signedIn(r); err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	containers, err := s.Viewers.ServiceLogContainers(r.Context(), id)
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	if containers == nil {
		return httpapi.ErrNotFound("service")
	}
	return httpapi.WriteJSON(w, http.StatusOK, containers)
}

// handlePlacementLogs is one container's logs.
func (s *AppState) handlePlacementLogs(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	view, err := s.Viewers.PlacementLogs(r.Context(), me.User.ID, id)
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	if view == nil {
		return httpapi.ErrNotFound("container")
	}
	return httpapi.WriteJSON(w, http.StatusOK, view)
}

// handleFleetTraffic is every service's requests at once.
func (s *AppState) handleFleetTraffic(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	view, err := s.Viewers.FleetTraffic(r.Context(), me.User.ID)
	if err != nil {
		return httpapi.ErrInternal(err)
	}
	return httpapi.WriteJSON(w, http.StatusOK, view)
}
