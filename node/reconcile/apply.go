package reconcile

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/bigint/meridian/proto"
)

func (n *node) Apply(unit *proto.Unit, offline *offlineState) error {
	fingerprint := unit.Fingerprint
	target := newUnitTarget(unit)
	app, reference := target.App, target.Reference
	// The last unit's outcome goes in the same post as this one's start.
	replaced := n.markApplying(unit, reference)
	if err := n.Flush(); err != nil {
		return err
	}
	slog.Info(fmt.Sprintf("applying deployment %s (%s)", unit.Deployment, unit.Image), "unit", unit.Key)

	restored := n.Restore(unit)
	if err := n.CheckCancelled(); err != nil {
		return err
	}
	if err := n.Store.Save(&n.State); err != nil {
		return err
	}
	var deployed error
	if restored != nil {
		deployed = fmt.Errorf("make its volume from the old node's data: %w", restored)
	} else {
		deployed = n.deployer().Deploy(unit)
	}
	// Interrupted: the state stays, so the next run applies the unit again.
	if err := n.CheckCancelled(); err != nil {
		return err
	}
	// Docker keeps it while a container still uses it.
	if replaced != nil {
		if err := n.Engine.RemoveImage(context.Background(), *replaced); err != nil {
			slog.Warn(err.Error(), "unit", unit.Key)
		}
	}

	outcome, message := applyOutcome(unit, deployed)
	serving := n.Serving()
	var address *string
	if serving != nil {
		if served, ok := serving.Get(app); ok {
			address = new(served.String())
		}
	}
	n.Record(unit.Key, unit.Deployment, outcome.Status, message, address)
	n.State.Units[unit.Key] = unitRecord{
		Service:     unit.Service,
		Deployment:  unit.Deployment,
		App:         app,
		Fingerprint: fingerprint,
		Outcome:     outcome,
		Error:       message,
		Address:     address,
		Image:       new(reference),
	}
	n.Refresh(offline, serving)
	return n.Store.Save(&n.State)
}

func (n *node) markApplying(unit *proto.Unit, reference string) *string {
	previous, found := n.State.Units[unit.Key]
	// Whatever served it still does while the new version starts.
	var address *string
	// Nothing else would ever remove the last apply's image.
	var replaced *string
	if found {
		address = previous.Address
		if previous.Image != nil && *previous.Image != reference {
			replaced = new(*previous.Image)
		}
	}
	n.Record(unit.Key, unit.Deployment, proto.UnitStatusApplying, nil, address)
	return replaced
}

func (n *node) deployer() *deployer {
	deployer := &deployer{
		Engine:   n.Engine,
		Proxy:    n.Proxy(),
		Shutdown: n.Shutdown,
		Firewall: n.Firewall,
	}
	if n.Gateway != nil {
		gateway := *n.Gateway
		deployer.DNS = &gateway
		deployer.Resolver = n.DNS
	}
	return deployer
}

func (n *node) Remove(key string, record unitRecord) error {
	removed := removeApp(n.Engine, n.Proxy(), record.App)
	if err := n.CheckCancelled(); err != nil {
		return err
	}
	if removed == nil {
		// A failed deployment's image, which no removed container took with it.
		if record.Image != nil {
			if err := n.Engine.RemoveImage(context.Background(), *record.Image); err != nil {
				slog.Warn(err.Error(), "unit", key)
			}
		}
		delete(n.State.Units, key)
		n.Record(key, record.Deployment, proto.UnitStatusRemoved, nil, nil)
		if err := n.Store.Save(&n.State); err != nil {
			return err
		}
		slog.Info("removed", "unit", key)
		return nil
	}
	message := proto.Cut(removed.Error(), proto.MaxErrorBytes)
	slog.Warn("remove failed: "+message, "unit", key)
	record.Outcome = outcomeFailed(time.Now())
	record.Error = new(message)
	n.Record(key, record.Deployment, proto.UnitStatusFailed, &message, record.Address)
	n.State.Units[key] = record
	return n.Store.Save(&n.State)
}

func applyOutcome(unit *proto.Unit, deployed error) (unitOutcome, *string) {
	if deployed == nil {
		slog.Info("succeeded", "unit", unit.Key)
		return outcomeSucceeded(), nil
	}
	message := proto.Cut(deployed.Error(), proto.MaxErrorBytes)
	slog.Warn("failed: "+message, "unit", unit.Key)
	return outcomeFailed(time.Now()), &message
}
