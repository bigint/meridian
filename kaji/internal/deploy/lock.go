package deploy

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/bigint/meridian/kaji/docker"
)

// LockHolderLabel is the lock container's label naming who holds it.
const LockHolderLabel = "meridian.lock.holder"

const (
	lockSinceLabel = "meridian.lock.since"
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
			LockHolderLabel: holder,
			lockSinceLabel:  time.Now().UTC().Format(time.RFC3339),
		},
	})
	if errors.Is(err, docker.ErrNameTaken) {
		c, ierr := d.Inspect(ctx, name)
		if ierr != nil {
			return nil, fmt.Errorf("lock %s is held: %w", name, ierr)
		}
		return nil, fmt.Errorf("lock held by %s since %s; if it is stale, restarting kaji node releases it",
			c.Labels[LockHolderLabel], c.Labels[lockSinceLabel])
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

// ReleaseLocksHeldBy removes every deploy lock on the host that holder
// holds, whatever app it is for, and returns how many it removed.
func ReleaseLocksHeldBy(ctx context.Context, d Docker, holder string) (int, error) {
	locks, err := d.List(ctx, map[string]string{LockHolderLabel: holder}, true)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range locks {
		if err := d.Remove(ctx, c.ID); err != nil && !errors.Is(err, docker.ErrNotFound) {
			return n, fmt.Errorf("release lock %s: %w", c.Name, err)
		}
		n++
	}
	return n, nil
}
