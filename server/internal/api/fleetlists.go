package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/bigint/meridian/server/internal/store/db"
)

// The deployment statuses, for the recent list's filter.
var deploymentStatuses = []string{"queued", "building", "deploying", "active", "failed", "cancelled", "removed"}

const (
	defaultRecentDeployments = 20
	maxRecentDeployments     = 100
)

// ListRecentDeployments is the newest deployments across every project.
func (s *server) ListRecentDeployments(ctx context.Context, req ListRecentDeploymentsRequestObject) (ListRecentDeploymentsResponseObject, error) {
	statuses := deploymentStatuses
	if raw := strings.TrimSpace(orZero(req.Params.Status)); raw != "" {
		statuses = nil
		for _, st := range strings.Split(raw, ",") {
			st = strings.TrimSpace(st)
			if !contains(deploymentStatuses, st) {
				return ListRecentDeployments422JSONResponse{Errors: map[string][]string{"status": {fmt.Sprintf("%q isn't a status", st)}}}, nil
			}
			statuses = append(statuses, st)
		}
	}
	limit := orZero(req.Params.Limit)
	if limit == 0 {
		limit = defaultRecentDeployments
	}
	if limit < 1 || limit > maxRecentDeployments {
		return ListRecentDeployments422JSONResponse{Errors: map[string][]string{"limit": {fmt.Sprintf("must be 1–%d", maxRecentDeployments)}}}, nil
	}
	rows, err := db.New(s.Store.ReadDB()).ListRecentDeployments(ctx, db.ListRecentDeploymentsParams{Statuses: statuses, Limit: int64(limit)})
	if err != nil {
		return nil, err
	}
	out := RecentDeploymentList{Deployments: make([]RecentDeployment, 0, len(rows))}
	for _, r := range rows {
		var actor *string
		if r.ActorID.Valid {
			name := r.ActorEmail.String
			if strings.TrimSpace(r.ActorName.String) != "" {
				name = r.ActorName.String
			}
			actor = &name
		}
		out.Deployments = append(out.Deployments, RecentDeployment{
			Id: r.ID, ServiceId: r.ServiceID, Kind: RecentDeploymentKind(r.Kind), CommitSha: r.CommitSha,
			CommitMessage: r.CommitMessage, Image: r.Image, Status: RecentDeploymentStatus(r.Status),
			Error: nullString(r.Error), Actor: actor, CreatedAt: r.CreatedAt.Time.UTC(),
			StartedAt: nullTime(r.StartedAt), FinishedAt: nullTime(r.FinishedAt),
			Service: NamedRef{Id: r.ServiceID, Name: r.ServiceName}, Project: NamedRef{Id: r.ProjectID, Name: r.ProjectName},
		})
	}
	return ListRecentDeployments200JSONResponse(out), nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// ProjectLogs is the live-log grant for every running container of the
// project's services, the first 20.
func (s *server) ProjectLogs(ctx context.Context, req ProjectLogsRequestObject) (ProjectLogsResponseObject, error) {
	q := db.New(s.Store.ReadDB())
	if _, err := q.GetProject(ctx, req.Id); errors.Is(err, sql.ErrNoRows) {
		return ProjectLogs404JSONResponse{Error: "Not found."}, nil
	} else if err != nil {
		return nil, err
	}
	rows, err := q.ListRunningPlacementsOfProject(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	var ps []logPlacement
	var ids []string
	for _, r := range rows {
		ps = append(ps, logPlacement{r.ID, r.ServerID, r.ContainerID, r.Name, r.Kind, r.Role.String, r.ServerName})
		ids = append(ids, fmt.Sprint(r.ID))
	}
	out, err := s.logView(ctx, "logs", ps, ids...)
	if err != nil {
		return nil, err
	}
	return ProjectLogs200JSONResponse(out), nil
}
