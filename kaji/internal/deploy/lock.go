package deploy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bigint/meridian/kaji/internal/docker"
)

const (
	lockHolderLabel = "meridian.lock.holder"
	lockSinceLabel  = "meridian.lock.since"
	// releaseTimeout bounds removing the lock, which runs on a context of
	// its own so that a cancelled deploy still releases it.
	releaseTimeout = 30 * time.Second
)

// takeLock creates (never starts) the lock container from image. It returns
// a release func that removes it; call it on every path.
func takeLock(ctx context.Context, d Docker, app, destination, image, holder string) (func() error, error) {
	name := LockName(app, destination)
	id, err := d.Create(ctx, name, docker.ContainerSpec{
		Image: image,
		Cmd:   []string{"true"},
		Labels: map[string]string{
			lockHolderLabel: holder,
			lockSinceLabel:  time.Now().UTC().Format(time.RFC3339),
		},
	})
	if errors.Is(err, docker.ErrNameTaken) {
		c, ierr := d.Inspect(ctx, name)
		if ierr != nil {
			return nil, fmt.Errorf("lock %s is held: %w", name, ierr)
		}
		return nil, fmt.Errorf("lock held by %s since %s; run 'kaji lock release' if it is stale",
			c.Labels[lockHolderLabel], c.Labels[lockSinceLabel])
	}
	if err != nil {
		return nil, fmt.Errorf("take lock: %w", err)
	}
	return func() error {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
		defer cancel()
		if err := d.Remove(rctx, id); err != nil {
			return fmt.Errorf("release lock: %w", err)
		}
		return nil
	}, nil
}

// ReleaseLock removes the deploy lock for app and destination. A missing lock
// is not an error.
func ReleaseLock(ctx context.Context, d Docker, app, destination string) error {
	c, err := d.Inspect(ctx, LockName(app, destination))
	if errors.Is(err, docker.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return d.Remove(ctx, c.ID)
}

// ReleaseLockHeldBy removes the deploy lock for app and destination only if
// holder holds it. A missing lock, or one someone else holds, is left as it
// is and reported as not released.
func ReleaseLockHeldBy(ctx context.Context, d Docker, app, destination, holder string) (released bool, err error) {
	c, err := d.Inspect(ctx, LockName(app, destination))
	if errors.Is(err, docker.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if c.Labels[lockHolderLabel] != holder {
		return false, nil
	}
	if err := d.Remove(ctx, c.ID); err != nil {
		return false, err
	}
	return true, nil
}
