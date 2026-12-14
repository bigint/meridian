package reconcile

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
)

func deployUp(state docker.State) bool {
	return state == docker.StateRunning || state == docker.StateRestarting || state == docker.StatePaused
}

// vacate stops every old container; restart policies go off first so none comes back beside the
// new one on a reboot.
func (d *deployer) vacate(unit *proto.Unit, all []docker.Summary) (*previousUnit, error) {
	engine := d.Engine
	var serving *docker.Summary
	for i := range all {
		container := &all[i]
		if !deployUp(container.State) {
			continue
		}
		if serving == nil || cmp.Or(cmp.Compare(container.Created, serving.Created), cmp.Compare(container.Name, serving.Name)) >= 0 {
			serving = container
		}
	}
	var previous *previousUnit
	if serving != nil {
		details, err := engine.Inspect(context.Background(), serving.ID)
		if err != nil {
			return nil, err
		}
		if details != nil {
			previous = &previousUnit{ID: serving.ID, Restart: details.Restart}
		}
	}
	for _, container := range all {
		var stopped error
		if deployUp(container.State) {
			stopped = engine.Retire(context.Background(), container.ID, proxyStopTimeout)
		} else {
			stopped = engine.NoRestart(context.Background(), container.ID)
		}
		if stopped != nil {
			d.restore(previous)
			return nil, stopped
		}
	}
	if previous != nil {
		slog.Info(fmt.Sprintf("stopped %s before starting the new version: it has a volume", docker.Short(previous.ID)), "unit", unit.Key)
	}
	return previous, nil
}

func (d *deployer) restore(previous *previousUnit) {
	if previous == nil {
		return
	}
	id := docker.Short(previous.ID)
	ctx, cancel := context.WithTimeout(context.Background(), deployDiscardTimeout)
	defer cancel()
	err := d.Engine.SetRestart(ctx, previous.ID, previous.Restart)
	if err == nil {
		err = d.Engine.Start(ctx, previous.ID)
	}
	switch {
	case ctx.Err() != nil:
		slog.Warn(fmt.Sprintf("start %s again: gave up after %ds", id, int64(deployDiscardTimeout.Seconds())))
	case err != nil:
		slog.Warn(fmt.Sprintf("start %s again: %s", id, err.Error()))
	default:
		slog.Info(fmt.Sprintf("started %s again", id))
	}
}

// discard stops and removes a new container; the image stays, so a retry pulls nothing.
func (d *deployer) discard(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), deployDiscardTimeout)
	defer cancel()
	gaveUp := func() bool {
		if ctx.Err() == nil {
			return false
		}
		slog.Warn(fmt.Sprintf("discard %s: gave up after %ds", docker.Short(id), int64(deployDiscardTimeout.Seconds())))
		return true
	}
	if err := d.Engine.Stop(ctx, id, proxyStopTimeout); err != nil {
		if gaveUp() {
			return
		}
		slog.Warn(fmt.Sprintf("discard %s: %s", docker.Short(id), err.Error()))
	}
	if err := d.Engine.Remove(ctx, id); err != nil {
		if gaveUp() {
			return
		}
		slog.Warn(fmt.Sprintf("discard %s: %s", docker.Short(id), err.Error()))
	}
}
