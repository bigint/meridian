package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/bigint/meridian/node/docker"
)

// switchTo has the proxy route the unit's domains to the container. A fresh container is watched,
// so a crash fails the switch at once, not after the whole health timeout.
func (d *deployer) switchTo(id string, name string, target unitTarget, fresh bool) error {
	service := target.App
	to := docker.Short(id) + ":" + strconv.FormatUint(uint64(target.Unit.Port), 10)
	request := proxySwitch{
		Service:       service,
		Target:        to,
		Hosts:         target.Unit.Domains,
		HealthPath:    target.Unit.HealthPath,
		HealthTimeout: target.HealthTimeout(),
	}
	stopped := false
	var failed error
	if fresh {
		deploying, stopDeploying := context.WithCancel(d.Shutdown)
		watching, stopWatching := context.WithCancel(context.Background())
		deployed := make(chan error, 1)
		down := make(chan error, 1)
		go func() { deployed <- d.Proxy.Deploy(deploying, request) }()
		go func() { down <- d.down(watching, id, name) }()
		select {
		case err := <-deployed:
			stopWatching()
			stopDeploying()
			failed = err
		case err := <-down:
			stopDeploying()
			stopWatching()
			if err := d.Engine.Stop(context.Background(), id, proxyStopTimeout); err != nil {
				slog.Warn(fmt.Sprintf("stop %s: %s", docker.Short(id), err.Error()))
			}
			stopped = true
			failed = err
		}
	} else {
		failed = d.Proxy.Deploy(d.Shutdown, request)
	}
	if failed == nil {
		slog.Info(fmt.Sprintf("switched %s to %s", service, to), "unit", target.Unit.Key)
		return nil
	}
	current, err := d.Proxy.Target(service)
	if err != nil {
		return &liveError{message: fmt.Sprintf("%s; outcome unknown (asking the proxy: %s); kept new container %s at %s; run 'docker exec meridian-proxy meridian-proxy list' on the host to see which target is serving", failed, err, name, to)}
	}
	if current == to {
		// It passed a check just before going down, so the proxy routes to it: start it again.
		if stopped {
			if err := d.Engine.Start(context.Background(), id); err != nil {
				slog.Warn(fmt.Sprintf("start %s again: %s", docker.Short(id), err.Error()))
			}
		}
		return &liveError{message: fmt.Sprintf("deploy interrupted after the proxy switched %s to %s; the new version is serving, old versions were not stopped; rerun to finish", service, to)}
	}
	return failed
}

// down watches a fresh container until it fails, which it gives as an error; it ends with ctx.
func (d *deployer) down(ctx context.Context, id string, name string) error {
	for {
		container, err := d.Engine.Inspect(ctx, id)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if container == nil {
			return errors.New(name + ": container gone after start")
		}
		if container.State != docker.StateRunning {
			return exitedError(name, container.State)
		}
		if container.Health != nil && *container.Health == docker.HealthUnhealthy {
			return errors.New(name + ": container is unhealthy")
		}
		// A crashing container may restart between looks: only the restart count tells.
		if container.Restarts > 0 {
			return errors.New(name + ": container restarted after start")
		}
		timer := time.NewTimer(deployHealthInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}
