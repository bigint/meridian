package deploy

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/server/store"
)

// Cancel cancels a deployment that is queued or building.
func Cancel(ctx context.Context, db store.DB, deploymentID uuid.UUID, now time.Time) error {
	cancelled, err := cancelUnbuilt(ctx, db, deploymentID, now)
	if err != nil {
		return wrap(err)
	}
	if cancelled {
		return nil
	}
	d, err := Get(ctx, db, deploymentID)
	if err != nil {
		return wrap(err)
	}
	if d != nil {
		return ErrNotCancellable
	}
	return ErrNotFound
}
