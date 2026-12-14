package deploy

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/registry"
	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

// Request is a deployment to queue.
type Request struct {
	ServiceID uuid.UUID
	Kind      Kind
	SHA       *string
	Message   *string
	Image     *string
	Actor     *uuid.UUID
}

// Queue queues a deployment of the service as set now, in its own transaction.
func Queue(ctx context.Context, st *store.Store, v *vault.Vault, request Request, now time.Time) (Deployment, error) {
	tx, err := st.Write(ctx)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	defer tx.Rollback(ctx)
	deployment, err := QueueTx(ctx, tx, v, request, now)
	if err != nil {
		return Deployment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, wrap(err)
	}
	return deployment, nil
}

// QueueTx is Queue inside the caller's transaction.
func QueueTx(ctx context.Context, db store.DB, v *vault.Vault, request Request, now time.Time) (Deployment, error) {
	return enqueue(ctx, db, v, request, true, now)
}

// enqueue: builds of an older commit leave the last head alone, or the next push would
// be compared against that commit.
func enqueue(ctx context.Context, db store.DB, v *vault.Vault, request Request, branchHead bool, now time.Time) (Deployment, error) {
	svc, err := service.Get(ctx, db, request.ServiceID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if svc == nil {
		return Deployment{}, ErrNotFound
	}
	variables, err := snapshot(ctx, db, v, svc.ID)
	if err != nil {
		return Deployment{}, err
	}
	source := svc.Settings.Source
	var image *string
	status := StatusQueued
	head := request.SHA
	if source.Kind == service.SourceKindImage {
		if source.Image == nil || request.Image == nil || !registry.Pins(*source.Image, *request.Image) {
			return Deployment{}, ErrSourceChanged
		}
		image = request.Image
		status = StatusDeploying
		head = request.Image
	}
	var message *string
	if request.Message != nil {
		if line, ok := firstLine(*request.Message); ok {
			message = &line
		}
	}
	deployment, err := create(ctx, db, newDeployment{
		ServiceID:     svc.ID,
		ActorID:       request.Actor,
		Kind:          request.Kind,
		CommitSHA:     request.SHA,
		CommitMessage: message,
		Image:         image,
		Settings:      svc.Settings,
		Variables:     variables,
		Status:        status,
		CreatedAt:     now,
	})
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if err := cancelQueued(ctx, db, svc.ID, &deployment.ID, now); err != nil {
		return Deployment{}, wrap(err)
	}
	if status == StatusDeploying {
		if err := CancelOlderDeploying(ctx, db, svc.ID, deployment.ID, now); err != nil {
			return Deployment{}, wrap(err)
		}
	}
	if branchHead && head != nil {
		if err := service.SetHead(ctx, db, svc.ID, *head, now); err != nil {
			return Deployment{}, wrap(err)
		}
	}
	return deployment, nil
}
