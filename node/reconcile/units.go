package reconcile

import (
	"context"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

const reconcileRetryAfter = 60 * time.Second

// JoinedAs notes the server id; a new one means this one was deleted and rejoined: apply and
// report everything again.
func (n *node) JoinedAs(server uuid.UUID) {
	if n.State.Server != nil && *n.State.Server != server {
		slog.Info("joined again as server " + server.String() + ": reporting every unit afresh")
		for key, record := range n.State.Units {
			record.Fingerprint = ""
			n.State.Units[key] = record
		}
		n.State.ProxySent = false
	}
	n.State.Server = &server
}

// Revive also gives the units whose service runs another version, which Due deploys again.
func (n *node) Revive(units []proto.Unit) map[string]struct{} {
	// A service moving off this node stays stopped.
	apps := map[string]struct{}{}
	for _, record := range n.State.Units {
		if _, exporting := n.State.Exporting[record.Service]; exporting {
			continue
		}
		apps[record.App] = struct{}{}
	}
	if len(apps) == 0 && len(units) == 0 {
		return map[string]struct{}{}
	}
	containers, err := n.Engine.ListLabelled(context.Background(), proto.AppLabel)
	if err != nil {
		slog.Warn("look at the units' containers: " + err.Error())
		return map[string]struct{}{}
	}
	revive(n.Engine, apps, containers)
	return reconcileOffVersion(units, containers)
}

func (n *node) Due(unit *proto.Unit, offVersion map[string]struct{}) bool {
	record, found := n.State.Units[unit.Key]
	if n.RestoreDue(unit) && (!found || reconcileRetryDue(record)) {
		return true
	}
	if !found || record.Fingerprint != unit.Fingerprint {
		return true
	}
	if record.Outcome.Failed() {
		return reconcileRetryDue(record)
	}
	_, off := offVersion[unit.Key]
	if off {
		slog.Info("runs another version than its deployment's: deploying it again", "unit", unit.Key)
	}
	return off
}

// FailWaiting marks every unit the pass would have applied as failed; else Meridian waits on this
// node until the deployment times out, with nothing to show why.
func (n *node) FailWaiting(desired *proto.Desired, failed error) {
	message := proto.Cut("the server couldn't apply it: "+failed.Error(), proto.MaxErrorBytes)
	at := time.Now()
	offVersion := map[string]struct{}{}
	for i := range desired.Units {
		unit := &desired.Units[i]
		if !n.Due(unit, offVersion) {
			continue
		}
		// Nothing of the unit was touched: what served it, and its image, stay.
		previous, found := n.State.Units[unit.Key]
		var address, image *string
		if found {
			address = previous.Address
			image = previous.Image
		}
		n.Record(unit.Key, unit.Deployment, proto.UnitStatusFailed, &message, address)
		n.State.Units[unit.Key] = unitRecord{
			Service:     unit.Service,
			Deployment:  unit.Deployment,
			App:         newUnitTarget(unit).App,
			Fingerprint: unit.Fingerprint,
			Outcome:     outcomeFailed(at),
			Error:       new(message),
			Address:     address,
			Image:       image,
		}
	}
	if err := n.Flush(); err != nil {
		slog.Warn(err.Error())
	}
}

func (n *node) RemoveUnwanted(desired *proto.Desired, units []*proto.Unit, fresh bool) error {
	wanted := map[string]struct{}{}
	wantedServices := map[uuid.UUID]struct{}{}
	for _, unit := range units {
		wanted[unit.Key] = struct{}{}
		wantedServices[unit.Service] = struct{}{}
	}
	removes := slices.Clone(desired.Remove)
	sort.Strings(removes)
	removes = slices.Compact(removes)
	for _, key := range removes {
		if _, ok := wanted[key]; ok {
			continue
		}
		var record unitRecord
		var due bool
		if have, found := n.State.Units[key]; found {
			record, due = have, reconcileRetryDue(have)
		} else if fresh {
			// Only on a fresh state: each lookup costs a Docker call.
			record, due = n.orphan(key, wantedServices)
		}
		if !due {
			continue
		}
		if err := n.Remove(key, record); err != nil {
			return err
		}
	}
	return nil
}

// orphan is a unit Meridian waits to hear removed though this node has no record of it, such as
// after lost state.
func (n *node) orphan(key string, wanted map[uuid.UUID]struct{}) (unitRecord, bool) {
	cut := strings.LastIndex(key, "-")
	if cut < 0 {
		return unitRecord{}, false
	}
	app := key[:cut]
	service, ok := proto.ServiceOfApp(app)
	if !ok {
		return unitRecord{}, false
	}
	if _, ok := wanted[service]; ok {
		return unitRecord{}, false
	}
	containers, err := n.Engine.List(context.Background(), [][2]string{{proto.AppLabel, app}})
	if err != nil {
		slog.Warn("look for its containers: "+err.Error(), "unit", key)
		return unitRecord{}, false
	}
	var newest *docker.Summary
	for i := range containers {
		if newest == nil || containers[i].Created >= newest.Created {
			newest = &containers[i]
		}
	}
	deployment := uuid.Nil
	if newest != nil {
		if label, ok := newest.Labels[proto.DeploymentIDLabel]; ok {
			if parsed, err := uuid.Parse(label); err == nil {
				deployment = parsed
			}
		}
		slog.Info("not in the state, but its containers are on the host", "unit", key)
	} else {
		slog.Info("not in the state, and none of its containers are on the host", "unit", key)
	}
	return unitRecord{
		Service:    service,
		Deployment: deployment,
		App:        app,
		Outcome:    outcomeSucceeded(),
	}, true
}

func reconcileOffVersion(units []proto.Unit, containers []docker.Summary) map[string]struct{} {
	running := map[string][]string{}
	for _, container := range containers {
		if container.State != docker.StateRunning {
			continue
		}
		app, ok := container.Labels[proto.AppLabel]
		if !ok {
			continue
		}
		running[app] = append(running[app], container.Labels[proto.VersionLabel])
	}
	off := map[string]struct{}{}
	for i := range units {
		target := newUnitTarget(&units[i])
		for _, version := range running[target.App] {
			if version != target.Version {
				off[units[i].Key] = struct{}{}
				break
			}
		}
	}
	return off
}

func reconcileRetryDue(record unitRecord) bool {
	if !record.Outcome.Failed() || record.Outcome.At == nil {
		return true
	}
	return !time.Now().Before(record.Outcome.At.Add(reconcileRetryAfter))
}
