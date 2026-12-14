package dns

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/bigint/meridian/node/docker"
)

const (
	containerName = "meridian-dns"
	stopTimeout   = 10 * time.Second
	readyTimeout  = 15 * time.Second
	readyInterval = 250 * time.Millisecond
)

var swap = docker.Swap{
	Name: containerName,
	Next: "meridian-dns-next",
	Old:  "meridian-dns-old",
}

var (
	errNotReady  = fmt.Errorf("the new resolver didn't listen within %s", readyTimeout)
	errCancelled = errors.New("interrupted")
)

// keep has the resolver's container running.
func keep(engine *docker.Engine, image string, shutdown context.Context) error {
	ctx := context.Background()
	if err := engine.Recover(ctx, swap); err != nil {
		return err
	}
	container, err := engine.Inspect(ctx, containerName)
	if err != nil {
		return err
	}
	if container == nil {
		return create(engine, containerName, image, shutdown)
	}
	if container.State == docker.StateRunning {
		return nil
	}
	if err := engine.Start(ctx, container.ID); err != nil {
		return err
	}
	slog.Info("started " + containerName)
	return nil
}

// upgrade moves a running resolver to the image, starting the new one before the old one stops.
func upgrade(engine *docker.Engine, image string, shutdown context.Context) error {
	ctx := context.Background()
	if err := engine.Recover(ctx, swap); err != nil {
		return err
	}
	old, err := engine.Inspect(ctx, containerName)
	if err != nil || old == nil {
		return err
	}
	if err := engine.Pull(shutdown, image, nil); err != nil {
		return err
	}
	imageID, err := engine.ImageID(ctx, image)
	if err != nil {
		return err
	}
	if old.ImageID == imageID {
		return nil
	}
	slog.Info("replacing " + containerName + " with " + image)
	if old.State != docker.StateRunning {
		if err := engine.Remove(ctx, old.ID); err != nil {
			return err
		}
		return create(engine, containerName, image, shutdown)
	}
	if err := create(engine, swap.Next, image, shutdown); err != nil {
		if removed := engine.Remove(ctx, swap.Next); removed != nil {
			return removed
		}
		return err
	}
	return engine.TakeOver(ctx, swap, old.ID, stopTimeout)
}

// remove stops the resolver; true when there was one.
func remove(engine *docker.Engine) (bool, error) {
	ctx := context.Background()
	if err := engine.Recover(ctx, swap); err != nil {
		return false, err
	}
	container, err := engine.Inspect(ctx, containerName)
	if err != nil || container == nil {
		return false, err
	}
	if err := engine.Stop(ctx, container.ID, stopTimeout); err != nil {
		return false, err
	}
	if err := engine.Remove(ctx, container.ID); err != nil {
		return false, err
	}
	return true, nil
}

// create starts a resolver and waits until it listens.
func create(engine *docker.Engine, name string, image string, shutdown context.Context) error {
	ctx := context.Background()
	if err := engine.Pull(shutdown, image, nil); err != nil {
		return err
	}
	instance := rand.Text()
	id, err := engine.Create(ctx, name, spec(image, instance))
	if err != nil {
		return err
	}
	if err := engine.Start(ctx, id); err != nil {
		return err
	}
	slog.Info("started " + name + " (" + image + ")")
	ready := readyPath(instance)
	deadline := time.Now().Add(readyTimeout)
	for {
		if _, err := os.Stat(ready); err == nil {
			// Best effort: it marks nothing else.
			os.Remove(ready)
			return nil
		}
		if !time.Now().Before(deadline) {
			return errNotReady
		}
		if shutdown.Err() != nil {
			return errCancelled
		}
		timer := time.NewTimer(readyInterval)
		select {
		case <-shutdown.Done():
			timer.Stop()
			return errCancelled
		case <-timer.C:
		}
	}
}

func spec(image string, instance string) docker.Spec {
	timeout := stopTimeout
	return docker.Spec{
		Image:       image,
		Cmd:         []string{"dns"},
		Env:         []string{instanceEnv + "=" + instance},
		Labels:      map[string]string{},
		Binds:       []string{dir + ":" + dir},
		Network:     "host",
		Restart:     docker.Restart{Policy: docker.RestartUnlessStopped},
		Sysctls:     map[string]string{},
		StopTimeout: &timeout,
		Healthcheck: true,
	}
}
