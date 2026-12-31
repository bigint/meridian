package deploy

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

func withVolume(settings service.Settings, volume *service.Volume) service.Settings {
	settings.Volume = nil
	if volume != nil {
		copied := *volume
		settings.Volume = &copied
	}
	return settings
}

// ChangeVolume sets the service's volume and deploys that alone: the build that runs, or
// is going out, with its own variables and nodes. Pending variables and drafts stay pending. A
// build on its way takes the new volume and deploys it when it lands; with nothing built yet it is
// only saved, and the next deploy carries it. Either way it answers nil. node, if given, is where
// the service runs from now on.
func ChangeVolume(ctx context.Context, db store.DB, svc *service.Service, volume *service.Volume, node *uuid.UUID, actor uuid.UUID, now time.Time) (*Deployment, error) {
	err := service.SetSettings(ctx, db, svc.ID, withVolume(svc.Settings, volume), now)
	if err != nil {
		return nil, wrap(err)
	}
	var draft *service.Settings
	if svc.Draft != nil {
		next := withVolume(*svc.Draft, volume)
		draft = &next
	}
	var nodes []uuid.UUID
	if node != nil {
		nodes = []uuid.UUID{*node}
	}
	// A picked node is staged for the next deploy, unless this one takes it below.
	_, err = db.Exec(ctx,
		"UPDATE services SET draft = $1, draft_nodes = COALESCE($2, draft_nodes) WHERE id = $3",
		draft, nodes, svc.ID)
	if err != nil {
		return nil, wrap(err)
	}
	done, err := db.Exec(ctx,
		`UPDATE deployments
           SET settings = CASE WHEN $1::jsonb IS NULL THEN settings - 'volume'
             ELSE jsonb_set(settings, '{volume}', $1) END,
               nodes = COALESCE($3, nodes), picked = picked OR $3::uuid[] IS NOT NULL
           WHERE service_id = $2 AND status IN ('queued', 'building')`,
		volume, svc.ID, nodes)
	if err != nil {
		return nil, wrap(err)
	}
	// Deploying now would cancel the build when it lands.
	if done.RowsAffected() > 0 {
		if err := clearDraftNodes(ctx, db, svc.ID, nodes != nil); err != nil {
			return nil, wrap(err)
		}
		return nil, nil
	}
	running, err := current(ctx, db, svc.ID)
	if err != nil {
		return nil, wrap(err)
	}
	if running == nil || running.Image == nil {
		return nil, nil
	}
	deployment, err := create(ctx, db, newDeployment{
		ServiceID:     svc.ID,
		ActorID:       &actor,
		Kind:          KindManual,
		CommitSHA:     running.CommitSHA,
		CommitMessage: running.CommitMessage,
		Image:         running.Image,
		Settings:      withVolume(running.Settings, volume),
		Variables:     running.Variables,
		Status:        StatusDeploying,
		CreatedAt:     now,
	})
	if err != nil {
		return nil, wrap(err)
	}
	err = CancelOlderDeploying(ctx, db, svc.ID, deployment.ID, now)
	if err != nil {
		return nil, wrap(err)
	}
	// Where the running one is, so a move on its way isn't undone.
	picked := nodes != nil || running.Status == StatusDeploying && running.Picked
	if nodes == nil {
		nodes = running.Nodes
	}
	if nodes != nil {
		_, err := db.Exec(ctx, "UPDATE deployments SET nodes = $1, picked = $2 WHERE id = $3",
			nodes, picked, deployment.ID)
		if err != nil {
			return nil, wrap(err)
		}
		deployment.Nodes, deployment.Picked = nodes, picked
	}
	if err := clearDraftNodes(ctx, db, svc.ID, node != nil); err != nil {
		return nil, wrap(err)
	}
	return &deployment, nil
}

// clearDraftNodes: the picked node went out with a deployment, so nothing is left staged.
func clearDraftNodes(ctx context.Context, db store.DB, serviceID uuid.UUID, picked bool) error {
	if !picked {
		return nil
	}
	_, err := db.Exec(ctx, "UPDATE services SET draft_nodes = NULL WHERE id = $1", serviceID)
	return err
}
