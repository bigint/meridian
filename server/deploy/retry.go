package deploy

import (
	"bytes"
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/service"
	"github.com/bigint/meridian/server/store"
	"github.com/bigint/meridian/server/vault"
)

// Retry only while nothing newer is on its way or live, else it would replace newer code
// or undo a rollback.
func Retry(ctx context.Context, st *store.Store, v *vault.Vault, deploymentID uuid.UUID, actor uuid.UUID, now time.Time) (Deployment, error) {
	tx, err := st.Write(ctx)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	defer tx.Rollback(ctx)
	old, err := Get(ctx, tx, deploymentID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if old == nil {
		return Deployment{}, ErrNotFound
	}
	svc, err := service.Get(ctx, tx, old.ServiceID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	if svc == nil {
		return Deployment{}, ErrNotFound
	}
	source := svc.Settings.Source
	retryable := (old.Status == StatusFailed || old.Status == StatusCancelled) &&
		old.CommitSHA != nil &&
		source.Kind == service.SourceKindRepo &&
		old.Settings.Source.SameBranch(source)
	if !retryable {
		return Deployment{}, ErrNotRetryable
	}
	newer, err := coming(ctx, tx, svc.ID, &old.ID)
	if err != nil {
		return Deployment{}, wrap(err)
	}
	superseded := newer != nil
	if !superseded {
		active, err := Active(ctx, tx, svc.ID)
		if err != nil {
			return Deployment{}, wrap(err)
		}
		superseded = active != nil && bytes.Compare(active.ID[:], old.ID[:]) > 0
	}
	if superseded {
		return Deployment{}, ErrNotRetryable
	}
	request := Request{
		ServiceID: svc.ID,
		Kind:      KindRedeploy,
		SHA:       old.CommitSHA,
		Message:   old.CommitMessage,
		Actor:     &actor,
	}
	deployment, err := enqueue(ctx, tx, v, request, false, now)
	if err != nil {
		return Deployment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Deployment{}, wrap(err)
	}
	return deployment, nil
}
