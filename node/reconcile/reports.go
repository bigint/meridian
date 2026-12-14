package reconcile

import (
	"errors"
	"log/slog"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

// Each error is at most 4 KiB, so a post stays well under what Meridian reads.
const reportsMaxUnits = 40

// Sent even unchanged, so Meridian knows this node has no connector it doesn't report.
const reportsConnectorsEvery = 60 * time.Second

func (n *node) Record(key string, deployment uuid.UUID, status proto.UnitStatus, message *string, address *string) {
	n.State.Unsent[key] = proto.UnitReport{
		Key:        key,
		Deployment: deployment,
		Status:     status,
		Error:      copyString(message),
		Address:    copyString(address),
	}
}

// noteConnectors is nil when Docker can't say which connectors run.
func (n *node) noteConnectors() *[]proto.Connector {
	running, err := tunnelRunning(n.Engine, n.State.Connectors)
	if err != nil {
		slog.Warn("tunnel connectors: " + err.Error())
		return nil
	}
	n.State.Connectors = running
	connectors := make([]proto.Connector, 0, len(running))
	for _, one := range running {
		connectors = append(connectors, one.Connector)
	}
	return &connectors
}

// Flush sends what Meridian hasn't heard yet. A refused post is logged and dropped.
func (n *node) Flush() error {
	connectors := n.noteConnectors()
	if !n.pending(connectors) || n.ReportsHeld {
		return n.Store.Save(&n.State)
	}

	keys := make([]string, 0, len(n.State.Unsent))
	for key := range n.State.Unsent {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var batches [][]string
	for start := 0; start < len(keys); start += reportsMaxUnits {
		end := min(start+reportsMaxUnits, len(keys))
		batches = append(batches, keys[start:end])
	}
	if len(batches) == 0 {
		// An empty post still carries the proxy's listener and the connectors.
		batches = append(batches, nil)
	}
	// With the first post; if that one fails they wait for the next measurement.
	volumes := n.VolumeSizes
	n.VolumeSizes = nil
	for index, batch := range batches {
		// Looked at again before each later post, so its connectors are never stale.
		if index > 0 {
			connectors = n.noteConnectors()
		}
		units := []proto.UnitReport{}
		for _, key := range batch {
			if unit, ok := n.State.Unsent[key]; ok {
				units = append(units, unit)
			}
		}
		sent := proto.Report{
			Units:      units,
			Proxy:      copyString(n.State.Proxy),
			Connectors: copyConnectors(connectors),
			Volumes:    volumes,
		}
		volumes = nil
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

func (n *node) pending(connectors *[]proto.Connector) bool {
	connectorsDue := false
	if connectors != nil {
		connectorsDue = n.ConnectorsSent == nil ||
			!slices.Equal(n.ConnectorsSent.Connectors, *connectors) ||
			time.Since(n.ConnectorsSent.At) >= reportsConnectorsEvery
	}
	return len(n.State.Unsent) > 0 ||
		len(n.VolumeSizes) > 0 ||
		(!n.State.ProxySent && n.State.Proxy != nil) ||
		connectorsDue
}

func (n *node) sent(sent proto.Report, took bool) {
	for _, unit := range sent.Units {
		// A newer status recorded meanwhile stays to be sent.
		if have, ok := n.State.Unsent[unit.Key]; ok && sameUnitReport(have, unit) {
			delete(n.State.Unsent, unit.Key)
		}
	}
	if sameString(sent.Proxy, n.State.Proxy) {
		n.State.ProxySent = true
	}
	if took && sent.Connectors != nil {
		n.ConnectorsSent = &connectorsSent{Connectors: *sent.Connectors, At: time.Now()}
	}
}

func reportsStatuses(report proto.Report) string {
	if len(report.Units) == 0 {
		return "of the proxy and tunnel connectors"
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
		sameString(a.Error, b.Error) &&
		sameString(a.Address, b.Address)
}

func sameString(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func copyString(s *string) *string {
	if s == nil {
		return nil
	}
	copied := *s
	return &copied
}

func copyConnectors(connectors *[]proto.Connector) *[]proto.Connector {
	if connectors == nil {
		return nil
	}
	copied := slices.Clone(*connectors)
	if copied == nil {
		copied = []proto.Connector{}
	}
	return &copied
}

func new(s string) *string {
	return &s
}
