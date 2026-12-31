package reconcile

import (
	"net/netip"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

// TestNewAddressIsKnownBeforeTheOldStops: another service calls this one by its private name.
func TestNewAddressIsKnownBeforeTheOldStops(t *testing.T) {
	w := newWorld(t)
	w.proxyRuns("proxy:2")
	w.node.Gateway = gateway()
	project := uuid.New()
	unit, caller := aUnit(project, "2"), aUnit(project, "1")
	w.runs(&caller, "1")
	old := w.runs(&unit, "1")
	w.node.State.Units[unit.Key] = unitRecord{
		Service: unit.Service, Deployment: uuid.New(), App: proto.AppName(unit.Service), Fingerprint: "1",
		Outcome: outcomeSucceeded(), Address: &old.Address,
	}
	if err := w.node.Apply(&unit, &offlineState{}); err != nil {
		t.Fatal(err)
	}
	address := w.docker.named(proto.ContainerName(proto.AppName(unit.Service), "2")).Address
	told, stopped := w.at("report "+unit.Key+" applying "+address), w.at("stop "+old.Name)
	if told < 0 || stopped < 0 || told > stopped {
		t.Fatalf("the old container must stop only once Meridian has the new address: %q", w.all())
	}
	w.node.Flush()
	if w.at("report "+unit.Key+" succeeded "+address) < stopped {
		t.Errorf("success must come last: %q", w.all())
	}
	if w.at("report "+unit.Key+" succeeded "+old.Address) >= 0 {
		t.Errorf("the old deployment was reported again: %q", w.all())
	}
}

func TestVolumeUnitStillStopsFirst(t *testing.T) {
	w := newWorld(t)
	w.proxyRuns("proxy:2")
	w.node.Gateway = gateway()
	project := uuid.New()
	unit, caller := aUnit(project, "2"), aUnit(project, "1")
	path, volume := "/data", uuid.New()
	unit.Volume, unit.VolumeID = &path, &volume
	w.runs(&caller, "1")
	old := w.runs(&unit, "1")
	if err := w.node.Apply(&unit, &offlineState{}); err != nil {
		t.Fatal(err)
	}
	if stopped, started := w.at("stop "+old.Name), w.at("start "+proto.ContainerName(proto.AppName(unit.Service), "2")); stopped < 0 || started < 0 || stopped > started {
		t.Fatalf("two containers had one volume: %q", w.all())
	}
}

func TestHandOverWaitsOnlyForCallers(t *testing.T) {
	project := uuid.New()
	unit := aUnit(project, "2")
	at := netip.MustParseAddr("10.0.5.2")
	for name, one := range map[string]struct {
		change func(w *world, offline *offlineState)
		waits  bool
	}{
		"nobody else":          {func(*world, *offlineState) {}, false},
		"another project here": {func(w *world, _ *offlineState) { other := aUnit(uuid.New(), "1"); w.runs(&other, "1") }, false},
		"its project here":     {func(w *world, _ *offlineState) { other := aUnit(project, "1"); w.runs(&other, "1") }, true},
		"its project on another node": {func(_ *world, offline *offlineState) {
			offline.Internal = map[uuid.UUID]map[string][]netip.Addr{project: {"api": {at}}}
		}, true},
		"no private names": {func(w *world, _ *offlineState) {
			other := aUnit(project, "1")
			w.runs(&other, "1")
			w.node.Gateway = nil
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			w.proxyRuns("proxy:2")
			w.node.Gateway = gateway()
			w.runs(&unit, "1")
			offline := &offlineState{}
			one.change(w, offline)
			handOver := deployHandOver
			deployHandOver = 300 * time.Millisecond
			defer func() { deployHandOver = handOver }()
			started := time.Now()
			if err := w.node.Apply(&unit, offline); err != nil {
				t.Fatal(err)
			}
			if waited := time.Since(started) >= deployHandOver; waited != one.waits {
				t.Errorf("waited %v, want %v", waited, one.waits)
			}
		})
	}
}

func TestHandOverEndsWithShutdown(t *testing.T) {
	w := newWorld(t)
	w.proxyRuns("proxy:2")
	w.node.Gateway = gateway()
	project := uuid.New()
	unit, caller := aUnit(project, "2"), aUnit(project, "1")
	w.runs(&caller, "1")
	old := w.runs(&unit, "1")
	shutdown, stop := contextStop(w)
	w.node.Shutdown = shutdown
	handOver := deployHandOver
	deployHandOver = time.Minute
	defer func() { deployHandOver = handOver }()
	go func() {
		for w.at("report "+unit.Key+" applying 10.") < 0 {
			time.Sleep(time.Millisecond)
		}
		stop()
	}()
	if err := w.node.Apply(&unit, &offlineState{}); err != errCancelled {
		t.Fatalf("got %v", err)
	}
	if w.at("stop "+old.Name) >= 0 {
		t.Fatalf("the old container stopped early: %q", w.all())
	}
	// The next run finishes it.
	deployHandOver = time.Millisecond
	w.node.Shutdown = t.Context()
	if err := w.node.Apply(&unit, &offlineState{}); err != nil {
		t.Fatal(err)
	}
	if w.at("stop "+old.Name) < 0 {
		t.Fatalf("the old container still runs: %q", w.all())
	}
}
