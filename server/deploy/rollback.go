package deploy

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

// Rollback deploys an older deployment's image, settings and variables again, and pauses
// auto-deploy so the next push doesn't undo it.
func Rollback(ctx context.Context, db store.DB, v *vault.Vault, deploymentID uuid.UUID, actor uuid.UUID, now time.Time) (Deployment, error) {
	old, err := Get(ctx, db, deploymentID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if old == nil {
		return Deployment{}, ErrNotFound
	}
	// Read under the write lock, as images are given up, so none goes in between.
	wentLive := old.Status == StatusActive || old.Status == StatusRemoved
	if !wentLive || old.Image == nil || old.ImageRemovedAt != nil {
		return Deployment{}, ErrNoImage
	}
	svc, err := service.Get(ctx, db, old.ServiceID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if svc == nil {
		return Deployment{}, ErrNotFound
	}
	// A volume is attached and removed only on purpose, never by going back to an older build.
	settings := old.Settings
	settings.Volume = svc.Settings.Volume
	vars, err := service.OpenDeploymentVariables(v, svc.ID, old.Variables)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if err := service.SetSettings(ctx, db, svc.ID, settings, now); err != nil {
		return Deployment{}, wrap(err)
	}
	if err := SetVariables(ctx, db, v, svc.ID, vars, now); err != nil {
		return Deployment{}, err
	}
	if svc.Settings.Source.Kind == service.SourceKindRepo {
		if err := service.PauseAutoDeploy(ctx, db, svc.ID, now); err != nil {
			return Deployment{}, wrap(err)
		}
	}
	// Stop builds and deploys too, so a failed rollback leaves the active one serving.
	_, err = db.Exec(ctx,
		`UPDATE deployments SET status = 'cancelled', finished_at = $1
         WHERE service_id = $2 AND status IN ('queued', 'building', 'deploying')`,
		now, svc.ID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	deployment, err := create(ctx, db, newDeployment{
		ServiceID:     svc.ID,
		ActorID:       &actor,
		Kind:          KindRollback,
		CommitSHA:     old.CommitSHA,
		CommitMessage: old.CommitMessage,
		Image:         old.Image,
		Settings:      settings,
		Variables:     old.Variables,
		Status:        StatusDeploying,
		CreatedAt:     now,
	})
	if err != nil {
		return Deployment{}, wrap(err)
	}
	return deployment, nil
}
