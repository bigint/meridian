package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/explore"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
)

func (s *AppState) queryRoutes() httpapi.Routes {
	return httpapi.Routes{
		{Pattern: "POST /api/query", Handler: s.handleQueryFleet},
		{Pattern: "POST /api/projects/{id}/query", Handler: s.handleQueryProject},
	}
}

// handleQueryFleet reads rows across the fleet: a page of rows and a histogram.
func (s *AppState) handleQueryFleet(w http.ResponseWriter, r *http.Request) error {
	body, err := httpapi.ReadJSON[model.QueryRequest](r)
	if err != nil {
		return err
	}
	return s.runQuery(r.Context(), w, nil, body)
}

// handleQueryProject reads rows in a project: a page of rows and a histogram.
func (s *AppState) handleQueryProject(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	body, err := httpapi.ReadJSON[model.QueryRequest](r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	if err := projectExists(ctx, s.Store.Read(), id); err != nil {
		return err
	}
	return s.runQuery(ctx, w, &id, body)
}

func (s *AppState) runQuery(ctx context.Context, w http.ResponseWriter, project *uuid.UUID, body model.QueryRequest) error {
	// The source picks the table: logs or http.
	if body.Source == "" {
		return httpapi.ErrUnreadable
	}
	ch := s.Clickhouse
	if err := historyCheck(ch); err != nil {
		return err
	}
	result, err := explore.Run(ctx, ch, s.Store, project, body)
	if err == nil {
		return httpapi.WriteJSON(w, http.StatusOK, result)
	}
	var queryErr model.QueryError
	if errors.As(err, &queryErr) {
		return httpapi.WriteJSON(w, http.StatusUnprocessableEntity, queryErr)
	}
	// A failure answers as history's do.
	return historyFailed(ch, err)
}
