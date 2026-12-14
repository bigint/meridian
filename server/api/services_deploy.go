package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/audit"
	"github.com/bigint/meridian/server/auth"
	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/httpapi"
	"github.com/bigint/meridian/server/hub"
	"github.com/bigint/meridian/server/model"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
)

func writeDeployment(w http.ResponseWriter, d deploy.Deployment) error {
	return httpapi.WriteJSON(w, http.StatusCreated, model.Created{ID: d.ID})
}

// branchHead reads the source's branch head, logging what GitHub refused.
func (s *AppState) branchHead(ctx context.Context, id uuid.UUID, source service.Source) (deploy.Head, error) {
	head, err := s.readHead(ctx, source)
	if err != nil {
		slog.Warn("read a branch head", "service", id, "error", err.Error())
		return deploy.Head{}, githubFailure(err)
	}
	return head, nil
}

// handleServiceApply deploys the staged changes; a build when they need one.
func (s *AppState) handleServiceApply(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	user := me.User
	// Read the staged branch's head now: the last one may be another branch's, or older than GitHub's.
	source, build, err := deploy.BuildSource(ctx, s.Store.Read(), s.Vault, id)
	if err != nil {
		return deployError(err, "service")
	}
	var headSource *service.Source
	var head *deploy.Head
	if build {
		read, err := s.branchHead(ctx, id, source)
		if err != nil {
			return err
		}
		headSource, head = &source, &read
	}
	// An image service runs the staged image's tag as it is now.
	image, err := s.pin(ctx, id, source)
	if err != nil {
		return err
	}
	d, err := deploy.Apply(ctx, s.Store, s.Vault, id, user.ID, headSource, head, image, store.Now())
	if err != nil {
		return deployError(err, "service")
	}
	s.deployed(ctx, d)
	if err := s.recordService(ctx, user, "service.apply", id, d.ID); err != nil {
		return err
	}
	return writeDeployment(w, d)
}

// recordService records a deploy of a service, in its own transaction.
func (s *AppState) recordService(ctx context.Context, user auth.User, action string, id uuid.UUID, deployment uuid.UUID) error {
	target, err := audit.Service(ctx, s.Store.Read(), id)
	if err != nil {
		return err
	}
	return audit.RecordAlone(ctx, s.Store, user.Actor(), action, target,
		map[string]any{"deployment": deployment})
}

// recordDeployment records a deploy made from a deployment, in its own transaction.
func (s *AppState) recordDeployment(ctx context.Context, user auth.User, action string, id uuid.UUID, deployment uuid.UUID) error {
	target, err := audit.Deployment(ctx, s.Store.Read(), id)
	if err != nil {
		return err
	}
	return audit.RecordAlone(ctx, s.Store, user.Actor(), action, target,
		map[string]any{"deployment": deployment})
}

// handleServiceRedeploy deploys the service again as it is set.
func (s *AppState) handleServiceRedeploy(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	user := me.User
	svc, err := service.Get(ctx, s.Store.Read(), id)
	if err != nil {
		return err
	}
	if svc == nil {
		return httpapi.ErrNotFound("service")
	}
	// An image service runs its tag as it is now.
	image, err := s.pin(ctx, id, svc.Settings.Source)
	if err != nil {
		return err
	}
	d, err := deploy.Redeploy(ctx, s.Store, s.Vault, id, user.ID, image, store.Now())
	if err != nil {
		return deployError(err, "service")
	}
	s.deployed(ctx, d)
	if err := s.recordService(ctx, user, "service.redeploy", id, d.ID); err != nil {
		return err
	}
	return writeDeployment(w, d)
}

// handleServiceDeployLatest builds the newest commit or pulls the image's tag, even with
// auto-deploy off.
func (s *AppState) handleServiceDeployLatest(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	user := me.User
	svc, err := service.Get(ctx, s.Store.Read(), id)
	if err != nil {
		return err
	}
	if svc == nil {
		return httpapi.ErrNotFound("service")
	}
	source := svc.Settings.Source
	pinned, err := s.pin(ctx, id, source)
	if err != nil {
		return err
	}
	if pinned != nil {
		d, made, err := deploy.PullLatest(ctx, s.Store, s.Vault, id, user.ID, *pinned, store.Now())
		if err != nil {
			return deployError(err, "service")
		}
		if made {
			s.deployed(ctx, d)
		}
		if err := s.recordService(ctx, user, "service.deploy_latest", id, d.ID); err != nil {
			return err
		}
		if made {
			return writeDeployment(w, d)
		}
		return httpapi.WriteJSON(w, http.StatusOK, model.Created{ID: d.ID})
	}
	head, err := s.branchHead(ctx, id, source)
	if err != nil {
		return err
	}
	d, err := deploy.DeployLatest(ctx, s.Store, s.Vault, id, user.ID, source, head, store.Now())
	if err != nil {
		return deployError(err, "service")
	}
	s.deployed(ctx, d)
	if err := s.recordService(ctx, user, "service.deploy_latest", id, d.ID); err != nil {
		return err
	}
	return writeDeployment(w, d)
}

// handleDeploymentRollback deploys this deployment's image, settings and variables again, and
// pauses auto-deploy.
func (s *AppState) handleDeploymentRollback(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	user := me.User
	d, err := deploy.Rollback(ctx, s.Store, s.Vault, id, user.ID, store.Now())
	if err != nil {
		return deployError(err, "deployment")
	}
	s.deployed(ctx, d)
	if err := s.recordDeployment(ctx, user, "deployment.rollback", id, d.ID); err != nil {
		return err
	}
	return writeDeployment(w, d)
}

// handleDeploymentRetry rebuilds a failed or cancelled deployment's commit with current settings
// and variables.
func (s *AppState) handleDeploymentRetry(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	user := me.User
	d, err := deploy.Retry(ctx, s.Store, s.Vault, id, user.ID, store.Now())
	if err != nil {
		return deployError(err, "deployment")
	}
	s.deployed(ctx, d)
	if err := s.recordDeployment(ctx, user, "deployment.retry", id, d.ID); err != nil {
		return err
	}
	return writeDeployment(w, d)
}

// handleDeploymentCancel cancels a queued or building deployment.
func (s *AppState) handleDeploymentCancel(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := deploy.Cancel(ctx, tx, id, store.Now()); err != nil {
		return deployError(err, "deployment")
	}
	target, err := audit.Deployment(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, me.User.Actor(), "deployment.cancel", target, map[string]any{}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	// The feed tells its service's pages: deployments are in it.
	s.Live.Changed([]hub.Topic{hub.TopicDeployment(id)})
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// handleServiceAutoDeploy resumes deploying on push.
func (s *AppState) handleServiceAutoDeploy(w http.ResponseWriter, r *http.Request) error {
	me, err := signedIn(r)
	if err != nil {
		return err
	}
	id, err := httpapi.PathUUID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	user := me.User
	svc, err := service.Get(ctx, s.Store.Read(), id)
	if err != nil {
		return err
	}
	if svc == nil {
		return httpapi.ErrNotFound("service")
	}
	settings := svc.Settings
	// Resuming also deploys what isn't running yet, so pushes made while paused deploy.
	resumes := svc.AutoDeployPausedAt != nil && settings.AutoDeploy
	source := settings.Source
	var catchUpTo *deployTarget
	if resumes {
		if source.Kind == service.SourceKindRepo {
			head, err := s.branchHead(ctx, id, source)
			if err != nil {
				return err
			}
			catchUpTo = &deployTarget{Commit: &head}
		} else {
			pinned, err := s.pin(ctx, id, source)
			if err != nil {
				return err
			}
			if pinned != nil {
				catchUpTo = &deployTarget{Image: *pinned}
			}
		}
	}
	tx, err := s.Store.Write(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	updated, err := tx.Exec(ctx,
		"UPDATE services SET auto_deploy_paused_at = NULL, updated_at = $1 WHERE id = $2",
		store.Now(), id)
	if err != nil {
		return err
	}
	if updated.RowsAffected() == 0 {
		return httpapi.ErrNotFound("service")
	}
	target, err := audit.Service(ctx, tx, id)
	if err != nil {
		return err
	}
	if err := audit.Record(ctx, tx, user.Actor(), "service.auto_deploy", target, map[string]any{"on": true}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if catchUpTo != nil {
		if err := s.catchUp(ctx, id, *catchUpTo, user.ID); err != nil {
			return err
		}
	}
	s.Live.Changed(s.World.ServiceTopics(id))
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// catchUp deploys what the service should run. A service that can't deploy, such as one
// whose image changed meanwhile, stays as it is.
func (s *AppState) catchUp(ctx context.Context, id uuid.UUID, to deployTarget, actor uuid.UUID) error {
	active, err := deploy.Active(ctx, s.Store.Read(), id)
	if err != nil {
		return err
	}
	if active != nil && to.Runs(*active) {
		return nil
	}
	request := to.Request(id, deploy.KindManual, actor)
	_, err = deploy.Queue(ctx, s.Store, s.Vault, request, store.Now())
	if err == nil {
		return nil
	}
	if errors.Is(err, deploy.ErrNotFound) || errors.Is(err, deploy.ErrSourceChanged) {
		slog.Warn("deploy on turning auto-deploy back on", "service", id, "error", err.Error())
		return nil
	}
	return httpapi.ErrInternal(err)
}
