package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/network"
)

func (d *deployer) start(id string, name string, target unitTarget) error {
	if err := d.Engine.Start(context.Background(), id); err != nil {
		return err
	}
	d.admit(id, target)
	if target.Routed() {
		return nil
	}
	if err := d.sleep(deploySettle, name); err != nil {
		return err
	}
	timeout := target.HealthTimeout()
	deadline := time.Now().Add(timeout)
	for {
		container, err := d.Engine.Inspect(context.Background(), id)
		if err != nil {
			return err
		}
		if container == nil {
			return errors.New(name + ": container gone after start")
		}
		if container.State != docker.StateRunning {
			return exitedError(name, container.State)
		}
		if container.Health == nil || *container.Health == docker.HealthHealthy {
			return nil
		}
		if *container.Health == docker.HealthUnhealthy {
			return errors.New(name + ": container is unhealthy")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("%s: container not healthy after %s (%s)", name, timeout, *container.Health)
		}
		if err := d.sleep(deployHealthInterval, name); err != nil {
			return err
		}
	}
}

// admit makes its project reachable, and its names resolve, while it is health-checked.
func (d *deployer) admit(id string, target unitTarget) {
	unit := target.Unit
	details, err := d.Engine.Inspect(context.Background(), id)
	if err != nil {
		slog.Warn(err.Error(), "unit", unit.Key)
		return
	}
	if details == nil {
		return
	}
	address, ok := v4(details.Addresses[network.Network])
	if !ok {
		return
	}
	if err := d.Firewall.Admit(address, unit.Project); err != nil {
		slog.Warn("firewall: "+err.Error(), "unit", unit.Key)
	}
	if d.Resolver != nil {
		d.Resolver.Admit(address, unit.Project)
	}
}

func (d *deployer) sleep(duration time.Duration, name string) error {
	if d.Shutdown.Err() != nil {
		return errors.New(name + ": interrupted")
	}
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-d.Shutdown.Done():
		return errors.New(name + ": interrupted")
	case <-timer.C:
		return nil
	}
}
