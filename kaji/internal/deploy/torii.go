package deploy

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/bigint/meridian/kaji/docker"
)

// UpgradeTorii replaces the host's Torii with image when it runs another
// image. It leaves alone a Torii it didn't make: one run with --rm is
// install.sh's, under a systemd unit, on a control server; install.sh
// upgrades that one. A missing Torii is left for the first deploy to create.
// The new image is pulled before the old proxy stops, so a failed pull
// changes nothing. Its volumes persist, so routes come back from
// state.json. Call it when no deploy is running on the host.
func UpgradeTorii(ctx context.Context, d Docker, image string, out io.Writer) error {
	c, err := d.Inspect(ctx, toriiName)
	if errors.Is(err, docker.ErrNotFound) || (err == nil && c.AutoRemove) {
		return nil
	}
	if err != nil {
		return err
	}

	pctx, cancel := context.WithTimeout(ctx, pullTimeout)
	err = d.Pull(pctx, image, nil)
	cancel()
	if err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	want, err := d.ImageID(ctx, image)
	if err != nil {
		return err
	}
	if c.ImageID == want {
		return nil
	}

	fmt.Fprintf(out, "replacing %s with %s; traffic on this server pauses until it is up\n", toriiName, image)
	if c.State == "running" {
		if err := d.Stop(ctx, c.ID, stopTimeout); err != nil {
			return err
		}
	}
	if err := d.Remove(ctx, c.ID); err != nil {
		return err
	}
	if err := d.EnsureNetwork(ctx, network, ""); err != nil {
		return err
	}
	id, err := d.Create(ctx, toriiName, toriiSpec(image))
	if err != nil {
		return err
	}
	if err := d.Start(ctx, id); err != nil {
		return err
	}
	if err := waitTorii(ctx, d); err != nil {
		return err
	}
	fmt.Fprintf(out, "started %s (%s)\n", toriiName, image)
	return nil
}

// EnsureTorii makes the host's Torii run: it pulls image and creates the
// proxy when there is none, and starts a stopped one. It never replaces a
// running one. kaji node calls it before a tunnel connector starts, so
// Cloudflare's requests always find Torii, even on a node with no units.
func EnsureTorii(ctx context.Context, d Docker, image string, out io.Writer) error {
	c, err := d.Inspect(ctx, toriiName)
	if err == nil {
		if c.State == "running" {
			return nil
		}
		if err := d.Start(ctx, c.ID); err != nil {
			return err
		}
		fmt.Fprintf(out, "started %s\n", toriiName)
		return waitTorii(ctx, d)
	}
	if !errors.Is(err, docker.ErrNotFound) {
		return err
	}
	pctx, cancel := context.WithTimeout(ctx, pullTimeout)
	err = d.Pull(pctx, image, nil)
	cancel()
	if err != nil {
		return fmt.Errorf("pull %s: %w", image, err)
	}
	if err := d.EnsureNetwork(ctx, network, ""); err != nil {
		return err
	}
	id, err := d.Create(ctx, toriiName, toriiSpec(image))
	if err != nil {
		return err
	}
	if err := d.Start(ctx, id); err != nil {
		return err
	}
	fmt.Fprintf(out, "started %s (%s)\n", toriiName, image)
	return waitTorii(ctx, d)
}
