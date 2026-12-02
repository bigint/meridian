package nodes

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/bigint/meridian/kaji/nodeapi"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	gitsync "github.com/bigint/meridian/server/internal/sync"
)

// ApplyDeployStatus moves the newest unfinished deploy of the project's app
// with the unit key along with what the servers assigned to the app have
// reported at the deploy's version: in_progress once any of them is applying
// it or has succeeded, completed/success once every one has succeeded, and
// completed/failure once any has failed. Reports for other versions, and
// from servers not assigned the app, don't count. An applying with no final
// report is never a failure: a node may be stopped mid-unit. Only nodes
// projects are touched; a project that is gone or in ci mode is left alone.
// Only reports made at or after the deploy's creation count. A deploy it
// completes is recorded in the activity trail, as CI's are.
func ApplyDeployStatus(ctx context.Context, q *db.Queries, projectID int64, unitKey string, now time.Time) error {
	project, err := q.GetProject(ctx, projectID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("deploy status: project %d: %w", projectID, err)
	}
	if project.DeployMode != "nodes" {
		return nil
	}
	apps, err := q.ListAppsByProject(ctx, projectID)
	if err != nil {
		return fmt.Errorf("deploy status: apps of project %d: %w", projectID, err)
	}
	reports, err := q.ListUnitReportsForApp(ctx, db.ListUnitReportsForAppParams{ProjectID: projectID, UnitKey: unitKey})
	if err != nil {
		return fmt.Errorf("deploy status: reports of %s: %w", unitKey, err)
	}
	byServer := make(map[int64]db.UnitReport, len(reports))
	for _, r := range reports {
		byServer[r.ServerID] = r
	}
	for _, app := range apps {
		if nodeapi.Key(app.Service, app.Destination) != unitKey {
			continue
		}
		if err := applyToApp(ctx, q, app, byServer, now); err != nil {
			return err
		}
	}
	return nil
}

func applyToApp(ctx context.Context, q *db.Queries, app db.App, byServer map[int64]db.UnitReport, now time.Time) error {
	d, err := q.GetNewestUnfinishedDeploy(ctx, app.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("deploy status: deploy of app %d: %w", app.ID, err)
	}
	servers, err := q.ListAppServers(ctx, app.ID)
	if err != nil {
		return fmt.Errorf("deploy status: servers of app %d: %w", app.ID, err)
	}
	if len(servers) == 0 {
		return nil // on purpose: with no assigned server nothing can decide it; Task 11 may refuse such deploys
	}

	var started, succeeded, failed int
	for _, s := range servers {
		r, ok := byServer[s.ID]
		// Only what the server said since the deploy was made counts, both on
		// Meridian's clock: a redeploy or a retry at the same version must not
		// be decided by rows left from before it.
		if !ok || r.Version != d.Version || r.ReportedAt.Time.Before(d.CreatedAt.Time) {
			continue
		}
		switch r.Status {
		case nodeapi.StatusApplying:
			started++
		case nodeapi.StatusSucceeded:
			started++
			succeeded++
		case nodeapi.StatusFailed:
			failed++
		}
	}

	next := d
	switch {
	case failed > 0:
		next.Status, next.Conclusion = "completed", sql.NullString{String: "failure", Valid: true}
	case succeeded == len(servers):
		next.Status, next.Conclusion = "completed", sql.NullString{String: "success", Valid: true}
	case started > 0:
		next.Status = "in_progress"
	default:
		return nil
	}
	at := store.NullTime{Time: store.Time{Time: now}, Valid: true}
	if !next.StartedAt.Valid {
		next.StartedAt = at
	}
	if next.Status == "completed" {
		next.FinishedAt = at
	}
	if next.Status == d.Status && next.Conclusion == d.Conclusion && next.StartedAt == d.StartedAt && next.FinishedAt == d.FinishedAt {
		return nil
	}
	err = q.UpdateDeployRun(ctx, db.UpdateDeployRunParams{
		ReleaseID: next.ReleaseID, Version: next.Version, Status: next.Status, Conclusion: next.Conclusion,
		CiRunID: next.CiRunID, CiUrl: next.CiUrl, CiUpdatedAt: next.CiUpdatedAt,
		StartedAt: next.StartedAt, FinishedAt: next.FinishedAt, UpdatedAt: store.Time{Time: now}, ID: next.ID,
	})
	if err != nil {
		return fmt.Errorf("deploy status: update deploy %d: %w", d.ID, err)
	}
	if next.Status == "completed" {
		if err := gitsync.RecordDeployOutcome(ctx, q, app, next, now); err != nil {
			return fmt.Errorf("deploy status: %w", err)
		}
	}
	return nil
}
