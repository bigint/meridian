package api

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
)

// The deployment statuses, for the recent list's filter.
var deploymentStatuses = []string{"queued", "building", "deploying", "active", "failed", "cancelled", "removed"}

const (
	defaultRecentDeployments = 20
	maxRecentDeployments     = 100
	defaultSummaryDays       = 7
	maxSummaryDays           = 30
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

// EventSummary is the activity of the last days, today included: a count
// for every day, by kind (the action's prefix) and the most active actors.
func (s *server) EventSummary(ctx context.Context, req EventSummaryRequestObject) (EventSummaryResponseObject, error) {
	days := orZero(req.Params.Days)
	if days == 0 {
		days = defaultSummaryDays
	}
	if days < 1 || days > maxSummaryDays {
		return EventSummary422JSONResponse{Errors: map[string][]string{"days": {fmt.Sprintf("must be 1–%d", maxSummaryDays)}}}, nil
	}
	today := s.clock().Truncate(24 * time.Hour)
	first := today.AddDate(0, 0, -(days - 1))
	since := store.Time{Time: first}
	q := db.New(s.Store.ReadDB())
	perDay, err := q.EventsPerDay(ctx, since)
	if err != nil {
		return nil, err
	}
	byKind, err := q.EventsByKind(ctx, since)
	if err != nil {
		return nil, err
	}
	actors, err := q.EventsTopActors(ctx, since)
	if err != nil {
		return nil, err
	}
	counts := map[string]int64{}
	for _, d := range perDay {
		counts[d.Day] = d.N
	}
	out := EventSummary{Days: days, PerDay: []DayCount{}, ByKind: []KindCount{}, TopActors: []ActorCount{}}
	for d := first; !d.After(today); d = d.AddDate(0, 0, 1) {
		day := d.Format(time.DateOnly)
		out.PerDay = append(out.PerDay, DayCount{Day: openapi_types.Date{Time: d}, Count: counts[day]})
	}
	for _, k := range byKind {
		out.ByKind = append(out.ByKind, KindCount{Kind: k.Kind, Count: k.N})
	}
	for _, a := range actors {
		name := "Meridian"
		switch {
		case strings.TrimSpace(a.ActorName.String) != "":
			name = a.ActorName.String
		case a.ActorEmail.Valid:
			name = a.ActorEmail.String
		}
		out.TopActors = append(out.TopActors, ActorCount{Actor: name, Count: a.N})
	}
	return EventSummary200JSONResponse(out), nil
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
