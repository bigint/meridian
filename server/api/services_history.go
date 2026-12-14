package api

import (
	"net/http"

	"github.com/jackc/pgx/v5"

	"github.com/bigint/meridian/server/clickhouse"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/service"
)

const deploymentsLimit int64 = 50

// handleServiceDeploymentsList lists the service's last 50 deployments, newest first.
func (s *AppState) handleServiceDeploymentsList(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	db := s.Store.Read()
	svc, err := service.Get(ctx, db, id)
	if err != nil {
		return err
	}
	if svc == nil {
		return httpapi.ErrNotFound("service")
	}
	rows, err := db.Query(ctx, "SELECT "+deploymentColumns+
		` FROM deployments d LEFT JOIN users u ON u.id = d.actor_id
           WHERE d.service_id = $1 ORDER BY d.id DESC LIMIT $2`,
		id, deploymentsLimit)
	if err != nil {
		return err
	}
	deployments, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.Deployment, error) {
		var d deploymentRow
		err := row.Scan(d.Fields()...)
		return d.Deployment(), err
	})
	if err != nil {
		return err
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.DeploymentList{Deployments: deployments})
}

// handleDeploymentBuildLog answers a deployment and its build log, the log's last 1 MiB.
func (s *AppState) handleDeploymentBuildLog(w http.ResponseWriter, r *http.Request) error {
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	db := s.Store.Read()
	d, log, err := deploy.WithBuildLog(ctx, db, id)
	if err != nil {
		return err
	}
	if d == nil {
		return httpapi.ErrNotFound("deployment")
	}
	deployment, err := loadDeployment(ctx, db, d.ID)
	if err != nil {
		return err
	}
	if deployment == nil {
		return httpapi.ErrNotFound("deployment")
	}
	retention, err := clickhouse.SavedRetention(ctx, s.Store)
	if err != nil {
		return err
	}
	return httpapi.WriteJSON(w, http.StatusOK, model.BuildLog{
		Log:        log,
		Truncated:  d.BuildLogCut,
		Deployment: *deployment,
		LogDays:    retention.EventDays,
	})
}
