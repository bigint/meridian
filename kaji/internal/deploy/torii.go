package deploy

import (
	"context"
	"errors"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/internal/docker"
)

// ToriiUpgrade brings Torii on every host of cfg to o.ToriiImage: it creates
// the proxy if it is missing and replaces it if its image differs. Its
// volumes persist, so routes come back from state.json. It takes no lock.
func ToriiUpgrade(ctx context.Context, cfg *appconfig.Config, o Options) error {
	o, err := o.normalize()
	if err != nil {
		return err
	}
	out := &syncWriter{w: o.Out}
	return eachHost(ctx, cfg.Hosts(), o, func(ctx context.Context, host string, d Docker) error {
		return upgradeTorii(ctx, d, host, o.ToriiImage, out)
	})
}

func upgradeTorii(ctx context.Context, d Docker, host, image string, out *syncWriter) error {
	pctx, cancel := context.WithTimeout(ctx, pullTimeout)
	err := d.Pull(pctx, image, nil)
	cancel()
	if err != nil {
		return err
	}
	want, err := d.ImageID(ctx, image)
	if err != nil {
		return err
	}
	if err := d.EnsureNetwork(ctx, network); err != nil {
		return err
	}

	c, err := d.Inspect(ctx, toriiName)
	switch {
	case errors.Is(err, docker.ErrNotFound):
	case err != nil:
		return err
	case c.ImageID == want:
		if c.State != "running" {
			if err := d.Start(ctx, c.ID); err != nil {
				return err
			}
			out.printf("%s: started %s", host, toriiName)
			return nil
		}
		out.printf("%s: %s is already %s", host, toriiName, image)
		return nil
	default:
		out.printf("%s: replacing %s with %s; traffic on this host pauses until the new proxy is up", host, toriiName, image)
		if err := d.Stop(ctx, c.ID, stopTimeout); err != nil {
			return err
		}
		if err := d.Remove(ctx, c.ID); err != nil {
			return err
		}
	}

	id, err := d.Create(ctx, toriiName, toriiSpec(image))
	if err != nil {
		return err
	}
	if err := d.Start(ctx, id); err != nil {
		return err
	}
	out.printf("%s: started %s (%s)", host, toriiName, image)
	return nil
}
