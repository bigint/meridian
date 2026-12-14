package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/form"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
)

const recentLimit int64 = 20

// handleRecentDeploymentsList answers the newest deployments fleet-wide, with their service and
// project.
func (s *AppState) handleRecentDeploymentsList(w http.ResponseWriter, r *http.Request) error {
	query := r.URL.Query()
	limit := recentLimit
	if query.Has("limit") {
		asked, err := strconv.ParseInt(query.Get("limit"), 10, 64)
		if err != nil {
			return httpapi.ErrUnreadable
		}
		if asked != 0 {
			limit = asked
		}
	}
	statuses, err := parseStatuses(query.Get("status"))
	if err != nil {
		return err
	}
	if limit < 0 {
		return form.Invalid("limit", "must be 1 or more")
	}
	words := make([]string, 0, len(statuses))
	for _, status := range statuses {
		words = append(words, status.String())
	}
	rows, err := s.Store.Read().Query(r.Context(), "SELECT "+deploymentColumns+
		`, s.name AS service_name, p.id AS project_id, p.name AS project_name
           FROM deployments d
           JOIN services s ON s.id = d.service_id
           JOIN projects p ON p.id = s.project_id
           LEFT JOIN users u ON u.id = d.actor_id
           WHERE d.status = ANY($1)
           ORDER BY d.id DESC LIMIT $2`,
		words, limit)
	if err != nil {
		return err
	}
	deployments, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.RecentDeployment, error) {
		var (
			serviceName, projectName string
			projectID                uuid.UUID
		)
		d, err := scanDeployment(row, &serviceName, &projectID, &projectName)
		if err != nil {
			return model.RecentDeployment{}, err
		}
		return model.RecentDeployment{
			ID:            d.ID,
			Kind:          d.Kind,
			CommitSHA:     d.CommitSHA,
			CommitMessage: d.CommitMessage,
			Image:         d.Image,
			Status:        d.Status,
			Error:         d.Error,
			Actor:         d.Actor,
			ActorEmail:    d.ActorEmail,
			CreatedAt:     d.CreatedAt,
			StartedAt:     d.StartedAt,
			FinishedAt:    d.FinishedAt,
			Service:       model.NamedRef{ID: d.ServiceID, Name: serviceName},
			Project:       model.NamedRef{ID: projectID, Name: projectName},
		}, nil
	})
	if err != nil {
		return err
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.RecentDeploymentList{Deployments: deployments})
}

// parseStatuses reads a comma list of statuses: every status when blank.
func parseStatuses(raw string) ([]deploy.Status, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return deploy.Statuses[:], nil
	}
	var statuses []deploy.Status
	for _, word := range strings.Split(raw, ",") {
		word = strings.TrimSpace(word)
		status, ok := deploy.ParseStatus(word)
		if !ok {
			return nil, form.Invalid("status", fmt.Sprintf("%q isn't a status", word))
		}
		statuses = append(statuses, status)
	}
	return statuses, nil
}
