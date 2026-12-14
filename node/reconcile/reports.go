package reconcile

import (
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// Each error is at most 4 KiB, so a post stays well under what Meridian reads.
const reportsMaxUnits = 40

// Whether the node serves is sent even unchanged, so Meridian knows it is still so.
const reportsServesEvery = 60 * time.Second

func (n *node) Record(key string, deployment uuid.UUID, status proto.UnitStatus, message *string, address *string) {
	n.State.Unsent[key] = proto.UnitReport{
		Key:        key,
		Deployment: deployment,
		Status:     status,
		Error:      message,
		Address:    address,
	}
}

// Flush sends what Meridian hasn't heard yet. A refused post is logged and dropped.
func (n *node) Flush() error {
	if !n.pending() || n.ReportsHeld {
		return n.Store.Save(&n.State)
	}

	batches := slices.Collect(slices.Chunk(slices.Sorted(maps.Keys(n.State.Unsent)), reportsMaxUnits))
	if len(batches) == 0 {
		// An empty post still carries the proxy's listener and whether the node serves.
		batches = append(batches, nil)
	}
	// With the first post; if that one fails they wait for the next measurement, or probe.
	volumes := n.VolumeSizes
	n.VolumeSizes = nil
	probes := n.Prober.Take()
	serves := n.ServesNow
	for _, batch := range batches {
		units := []proto.UnitReport{}
		for _, key := range batch {
			units = append(units, n.State.Unsent[key])
		}
		sent := proto.Report{
			Units:   units,
			Proxy:   n.State.Proxy,
			Volumes: volumes,
			Probes:  probes,
			Serves:  serves,
		}
		volumes = nil
		probes = nil
		err := n.API.Report(n.Shutdown, sent)
		if err != nil && n.Shutdown.Err() != nil {
			// Stopping: the rest stays for the next run.
			break
		}
		took := err == nil
		if err != nil {
			var rejected *invalidReportError
			if !errors.As(err, &rejected) {
				n.ReportsHeld = true
				slog.Warn("report " + reportsStatuses(sent) + ": " + err.Error())
				break
			}
			slog.Warn("report " + reportsStatuses(sent) + " refused, dropped: " + err.Error())
		}
		n.sent(sent, took)
	}
	return n.Store.Save(&n.State)
}

func (n *node) pending() bool {
	servesDue := n.ServesNow != nil &&
		(!proto.SamePtr(n.ServesNow, n.ServesSent) || time.Since(n.ServesSentAt) >= reportsServesEvery)
	return len(n.State.Unsent) > 0 ||
		len(n.VolumeSizes) > 0 ||
		n.Prober.Pending() ||
		servesDue ||
		(!n.State.ProxySent && n.State.Proxy != nil)
}

func (n *node) sent(sent proto.Report, took bool) {
	for _, unit := range sent.Units {
		// A newer status recorded meanwhile stays to be sent.
		if have, ok := n.State.Unsent[unit.Key]; ok && sameUnitReport(have, unit) {
			delete(n.State.Unsent, unit.Key)
		}
	}
	if proto.SamePtr(sent.Proxy, n.State.Proxy) {
		n.State.ProxySent = true
	}
	if took && sent.Serves != nil {
		n.ServesSent = sent.Serves
		n.ServesSentAt = time.Now()
	}
}

func reportsStatuses(report proto.Report) string {
	if len(report.Units) == 0 {
		return "of the proxy"
	}
	parts := make([]string, 0, len(report.Units))
	for _, unit := range report.Units {
		parts = append(parts, unit.Key+" "+unit.Status.String())
	}
	return strings.Join(parts, ", ")
}

func sameUnitReport(a, b proto.UnitReport) bool {
	return a.Key == b.Key &&
		a.Deployment == b.Deployment &&
		a.Status == b.Status &&
		proto.SamePtr(a.Error, b.Error) &&
		proto.SamePtr(a.Address, b.Address)
}
