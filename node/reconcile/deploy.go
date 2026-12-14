// A unit with a volume never runs two containers at once: two copies must never write one data
// directory.

package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/bigint/meridian/node/dns"
	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/network"
	"github.com/bigint/meridian/proto"
)

const (
	deploySettle         = 5 * time.Second
	deployHealthInterval = 1 * time.Second
	// Discarding and restoring run even after an interruption, so they get their own bound.
	deployDiscardTimeout = 60 * time.Second
)

// liveError is a deploy that failed after the proxy routed, or may have routed, to the new
// container, so the container must stay.
type liveError struct {
	message string
}

func (e *liveError) Error() string {
	return e.message
}

// deployIsLive is an error after which the proxy routes, or may route, to the new container.
func deployIsLive(err error) bool {
	var live *liveError
	return errors.As(err, &live)
}

func exitedError(name string, state docker.State) error {
	return fmt.Errorf("%s: container %s after start", name, state)
}

type deployer struct {
	Engine   *docker.Engine
	Proxy    proxyHandle
	Shutdown context.Context
	DNS      *netip.Addr
	// Nil without a private DNS.
	Resolver *dns.Resolver
	Firewall *network.Firewall
}

type previousUnit struct {
	ID      string
	Restart docker.Restart
}

type launchedUnit struct {
	ID       string
	Previous *previousUnit
	Vacated  bool
}

func (d *deployer) prepare(unit *proto.Unit, target unitTarget) (string, error) {
	engine := d.Engine
	if err := d.Proxy.Ensure(d.Shutdown); err != nil {
		return "", err
	}
	if err := engine.Pull(d.Shutdown, target.Reference, unit.RegistryAuth); err != nil {
		return "", err
	}
	slog.Info("image "+target.Reference+" is here", "unit", unit.Key)
	imageID, err := engine.ImageID(context.Background(), target.Reference)
	if err != nil {
		return "", err
	}
	if volume, ok := target.Volume(); ok {
		labels := map[string]string{
			proto.ServiceIDLabel: unit.Service.String(),
			proto.ProjectIDLabel: unit.Project.String(),
		}
		if err := engine.EnsureVolume(context.Background(), volume, labels); err != nil {
			return "", err
		}
	}
	return imageID, nil
}

func (d *deployer) Deploy(unit *proto.Unit) error {
	target := newUnitTarget(unit)
	engine := d.Engine
	imageID, err := d.prepare(unit, target)
	if err != nil {
		return err
	}

	name := target.ContainerName()
	hostCPUs, err := engine.CPUs(context.Background())
	if err != nil {
		return err
	}
	spec := target.Spec(d.DNS, hostCPUs)
	hash := spec.Labels[deploySpecHashLabel]
	existing, err := engine.List(context.Background(), [][2]string{{proto.AppLabel, target.App}})
	if err != nil {
		return err
	}
	vacate := target.HasVolume()
	all := slices.Clone(existing)
	plan := deployPlan(name, imageID, hash, existing)

	kept := plan.Keep != nil
	vacated := false
	var previous *previousUnit
	var id string
	if kept {
		id = *plan.Keep
	} else {
		launched, err := d.launch(target, name, spec, plan.Rename, all, vacate)
		if err != nil {
			return err
		}
		vacated = launched.Vacated
		previous = launched.Previous
		id = launched.ID
	}

	if err := d.route(id, name, target, kept); err != nil {
		if !kept && !deployIsLive(err) {
			d.discard(id)
			d.restore(previous)
		}
		return err
	}
	return d.clearOld(plan, vacated, imageID)
}

// launch makes and starts the new container; with vacate, every old one stops first.
func (d *deployer) launch(target unitTarget, name string, spec docker.Spec, rename *docker.Summary, all []docker.Summary, vacate bool) (launchedUnit, error) {
	engine := d.Engine
	unit := target.Unit
	vacated := false
	var previous *previousUnit
	if rename != nil {
		now := time.Now().Unix()
		if err := engine.Rename(context.Background(), rename.ID, name+"_replaced_"+strconv.FormatInt(now, 10)); err != nil {
			return launchedUnit{}, err
		}
	}
	if vacate {
		stopped, err := d.vacate(unit, all)
		if err != nil {
			return launchedUnit{}, err
		}
		previous = stopped
		vacated = true
	}
	id, err := engine.Create(context.Background(), name, spec)
	if err != nil {
		d.restore(previous)
		return launchedUnit{}, err
	}
	if err := d.start(id, name, target); err != nil {
		d.discard(id)
		d.restore(previous)
		return launchedUnit{}, err
	}
	slog.Info("started "+name, "unit", unit.Key)
	return launchedUnit{ID: id, Previous: previous, Vacated: vacated}, nil
}

func (d *deployer) route(id string, name string, target unitTarget, kept bool) error {
	if target.Routed() {
		return d.switchTo(id, name, target, !kept)
	}
	// A unit with no domains left must not keep routing to old containers about to stop.
	return d.Proxy.Remove(target.App)
}

func (d *deployer) clearOld(plan unitPlan, vacated bool, imageID string) error {
	engine := d.Engine
	// Whatever still routes to the old containers stops first.
	var old []string
	for _, container := range plan.Stop {
		old = append(old, container.ID)
	}
	if plan.Rename != nil {
		old = append(old, plan.Rename.ID)
	}
	if err := d.Proxy.Unroute(old); err != nil {
		return err
	}
	if !vacated {
		for _, container := range plan.Stop {
			if err := engine.Retire(context.Background(), container.ID, proxyStopTimeout); err != nil {
				return err
			}
		}
	}
	// The renamed container already stopped: keep it off on a reboot too.
	if plan.Rename != nil && plan.Rename.State != docker.StateRunning {
		if err := engine.NoRestart(context.Background(), plan.Rename.ID); err != nil {
			return err
		}
	}
	for _, container := range plan.Prune {
		if err := engine.Remove(context.Background(), container.ID); err != nil {
			return err
		}
	}
	deployRemoveImages(engine, plan.Prune, imageID)
	return nil
}

func deployRemoveImages(engine *docker.Engine, removed []docker.Summary, serving string) {
	var images []string
	for _, container := range removed {
		if container.ImageID != "" && container.ImageID != serving {
			images = append(images, container.ImageID)
		}
	}
	slices.Sort(images)
	images = slices.Compact(images)
	for _, image := range images {
		if err := engine.RemoveImage(context.Background(), image); err != nil {
			slog.Warn(err.Error())
		}
	}
}
