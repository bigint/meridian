package reconcile

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

// unwritable has every save of the node's state fail, as a full disk does.
func (w *world) unwritable() {
	// Under a file, where no directory can be.
	file := filepath.Join(filepath.Dir(w.node.Store.Path), "file")
	_ = os.WriteFile(file, nil, 0o600)
	w.node.Store.Path = filepath.Join(file, "state.json")
	w.node.OfflineStore.Path = w.node.Store.Path + ".offline"
}

func TestRemovalsGoOnWhenTheStateCannotBeSaved(t *testing.T) {
	w := newWorld(t)
	w.proxyRuns("proxy:2")
	unit := aUnit(uuid.New(), "1")
	old := w.runs(&unit, "1")
	w.node.State.Units[unit.Key] = unitRecord{Service: unit.Service, App: proto.AppName(unit.Service), Outcome: outcomeSucceeded()}
	w.docker.unused = []string{"sha256:left"}
	w.node.SweepAt = time.Now().Add(-time.Second)
	w.unwritable()
	volume := uuid.New()
	desired := &proto.Desired{Revision: "1", Server: uuid.New(), Remove: []string{unit.Key}, DropVolumes: []uuid.UUID{volume}}
	if err := w.node.Pass(desired); err != nil {
		t.Fatal(err)
	}
	for _, wanted := range []string{"rm " + old.Name, "rm volume " + proto.VolumeName(volume), "rmi sha256:left", "report " + unit.Key + " removed"} {
		if w.at(wanted) < 0 {
			t.Errorf("no %q: %q", wanted, w.all())
		}
	}
}

// A restart that forgot the move would start the service again beside its moved volume.
func TestMoveWaitsUntilItIsSaved(t *testing.T) {
	w := newWorld(t)
	w.proxyRuns("proxy:2")
	unit := aUnit(uuid.New(), "1")
	old := w.runs(&unit, "1")
	desired := &proto.Desired{Revision: "1", Server: uuid.New(), Exports: []proto.Export{{Service: unit.Service, Deployment: uuid.New()}}}
	path, offline := w.node.Store.Path, w.node.OfflineStore.Path
	w.unwritable()
	if err := w.node.Pass(desired); err != nil {
		t.Fatal(err)
	}
	if w.at("stop "+old.Name) >= 0 {
		t.Fatal("the move began with nothing saved of it")
	}
	w.node.Store.Path, w.node.OfflineStore.Path = path, offline
	if err := w.node.Pass(desired); err != nil {
		t.Fatal(err)
	}
	if w.at("stop "+old.Name) < 0 {
		t.Fatal("the move never began")
	}
}

// A restart that forgot the restore would make the volume again, over what the service wrote.
func TestRestoredUnitStartsOnlyOnceSaved(t *testing.T) {
	w := newWorld(t)
	w.proxyRuns("proxy:2")
	unit := aUnit(uuid.New(), "1")
	from, volume, at := uuid.New(), uuid.New(), "/data"
	unit.VolumeFrom, unit.VolumeID, unit.Volume = &from, &volume, &at
	w.node.State.Restored[unit.Service] = from
	w.unwritable()
	if err := w.node.Apply(&unit, &offlineState{}); err != nil {
		t.Fatal(err)
	}
	record := w.node.State.Units[unit.Key]
	if !record.Outcome.Failed() || w.at("start ") >= 0 {
		t.Fatalf("got %v: %q", record.Outcome, w.all())
	}
}

func TestFullDiskIsSweptSoon(t *testing.T) {
	w := newWorld(t)
	w.docker.unused = []string{"sha256:left"}
	full := fmt.Errorf("write state: %w", syscall.ENOSPC)
	w.node.unsaved(full)
	w.node.Sweep()
	if w.at("rmi sha256:left") < 0 {
		t.Fatal("not swept")
	}
	w.node.unsaved(full)
	if !w.node.SweepAt.After(time.Now()) {
		t.Fatal("a disk that stays full is swept every pass")
	}
}

// connector is the tunnel connector's container; nil when there is none.
func (w *world) connector() *fakeContainer {
	w.docker.mu.Lock()
	defer w.docker.mu.Unlock()
	for _, container := range w.docker.containers {
		if _, ok := container.Labels[tunnelHashLabel]; ok {
			return container
		}
	}
	return nil
}

func TestTunnelConnectsOnlyOnceTheProxyRuns(t *testing.T) {
	w := newWorld(t)
	desired := &proto.Desired{Revision: "1", Server: uuid.New(), Tunnel: &proto.Tunnel{Token: "token"}}
	if err := w.node.Pass(desired); err != nil {
		t.Fatal(err)
	}
	connector := w.connector()
	if connector == nil || connector.State != "running" {
		t.Fatalf("no connector: %q", w.all())
	}
	if w.at("start "+proto.ProxyName) < 0 || w.at("start "+proto.ProxyName) > w.at("start "+connector.Name) {
		t.Fatalf("the connector started before the proxy: %q", w.all())
	}
}

// A full disk mustn't take a server that serves out of the tunnel.
func TestTunnelConnectsWhenTheStateCannotBeSaved(t *testing.T) {
	w := newWorld(t)
	w.unwritable()
	desired := &proto.Desired{Revision: "1", Server: uuid.New(), Tunnel: &proto.Tunnel{Token: "token"}}
	if err := w.node.Pass(desired); err != nil {
		t.Fatal(err)
	}
	if w.connector() == nil {
		t.Fatalf("no connector: %q", w.all())
	}
}

func TestServerThatRunsNoneOfItsUnitsLeavesTheTunnel(t *testing.T) {
	w := newWorld(t)
	tunnel := &proto.Tunnel{Token: "token"}
	if err := w.node.Pass(&proto.Desired{Revision: "1", Server: uuid.New(), Tunnel: tunnel}); err != nil {
		t.Fatal(err)
	}
	unit := aUnit(uuid.New(), "1")
	w.node.State.Units[unit.Key] = unitRecord{Service: unit.Service, App: proto.AppName(unit.Service), Outcome: outcomeSucceeded()}
	holding := false
	w.node.holdTunnel(&holding)
	if state := w.connector().State; state != "exited" {
		t.Fatalf("the connector is %s", state)
	}
	holding = true
	w.node.holdTunnel(&holding)
	if state := w.connector().State; state != "running" {
		t.Fatalf("the connector is %s", state)
	}
}

func shortReady(t *testing.T) {
	ready := proxyReadyTimeout
	proxyReadyTimeout = 300 * time.Millisecond
	t.Cleanup(func() { proxyReadyTimeout = ready })
}

func TestProxyThatStoppedAnsweringIsReplaced(t *testing.T) {
	shortReady(t)
	w := newWorld(t)
	old := w.proxyRuns("proxy:1")
	w.proxy.hung = true
	if err := w.node.Proxy().Ensure(t.Context()); err != nil {
		t.Fatal(err)
	}
	now := w.docker.named(proto.ProxyName)
	if now == nil || now.ID == old.ID || now.Image != "proxy:2" || w.docker.named(old.ID) != nil {
		t.Fatalf("got %+v: %q", now, w.all())
	}
	if w.at("start "+proxySwap.Next) > w.at("stop "+proxySwap.Old) {
		t.Fatalf("no proxy ran between the two: %q", w.all())
	}
}

func TestUpgradeStandsWhenPeeringIsNotPersisted(t *testing.T) {
	w := newWorld(t)
	old := w.proxyRuns("proxy:1")
	w.proxy.peering = http.StatusInternalServerError
	w.node.Offline = &offlineState{}
	w.node.PeeringApplied = &proto.Peering{}
	if err := w.node.UpgradeProxy(); err != nil {
		t.Fatal(err)
	}
	if now := w.docker.named(proto.ProxyName); now == nil || now.ID == old.ID {
		t.Fatalf("the old proxy came back: %q", w.all())
	}
	w.proxy.set(func() { w.proxy.peering = 0 })
	before := len(w.all())
	if err := w.node.PushRoutes(w.node.Offline); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(w.all()[before:], "peering") {
		t.Fatal("the peering wasn't set again")
	}
}

func TestProxyMemoryLimit(t *testing.T) {
	for host, want := range map[int64]int64{0: 2 << 30, 1 << 30: 512 << 20, 64 << 30: 2 << 30} {
		w := newWorld(t)
		w.docker.memory = host
		if err := w.node.Proxy().Ensure(t.Context()); err != nil {
			t.Fatal(err)
		}
		made := w.docker.named(proto.ProxyName)
		if made.Memory != want {
			t.Errorf("host of %d bytes: limited to %d, want %d", host, made.Memory, want)
		}
		if soft := fmt.Sprintf("GOMEMLIMIT=%d", want/10*9); !slices.Contains(made.Env, soft) {
			t.Errorf("host of %d bytes: %q, want %s", host, made.Env, soft)
		}
	}
}

func moving(t *testing.T, w *world) proto.Export {
	unit := aUnit(uuid.New(), "1")
	volume := uuid.New()
	container := w.runs(&unit, "1")
	container.Volumes = map[string]string{proto.VolumeName(volume): "/data"}
	return proto.Export{Service: unit.Service, Deployment: uuid.New(), Volume: volume, Upload: true}
}

func shortStall(t *testing.T) {
	stall := moveStall
	moveStall = 200 * time.Millisecond
	t.Cleanup(func() { moveStall = stall })
}

const statHeader = "X-Docker-Container-Path-Stat"

func TestStalledVolumeIsGivenUp(t *testing.T) {
	shortStall(t)
	w := newWorld(t)
	export := moving(t, w)
	w.docker.archive = func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set(statHeader, "e30=")
		_, _ = io.WriteString(rw, "some")
		_ = http.NewResponseController(rw).Flush()
		<-r.Context().Done()
	}
	w.meridian.take = func(_ http.ResponseWriter, r *http.Request) { _, _ = io.Copy(io.Discard, r.Body) }
	ended := make(chan error, 1)
	go func() { ended <- w.node.export(export) }()
	select {
	case err := <-ended:
		if err != errMoveStalled {
			t.Fatalf("got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still sending")
	}
}

func TestSlowVolumeIsSentWhole(t *testing.T) {
	shortStall(t)
	w := newWorld(t)
	export := moving(t, w)
	w.docker.archive = func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set(statHeader, "e30=")
		// Longer in all than any one wait may be.
		for range 8 {
			time.Sleep(60 * time.Millisecond)
			_, _ = io.WriteString(rw, "part")
			_ = http.NewResponseController(rw).Flush()
		}
	}
	var got []byte
	w.meridian.take = func(_ http.ResponseWriter, r *http.Request) { got, _ = io.ReadAll(r.Body) }
	if err := w.node.export(export); err != nil {
		t.Fatal(err)
	}
	if len(got) != 32 {
		t.Fatalf("got %d bytes", len(got))
	}
}

func TestMeasuringVolumesIsBounded(t *testing.T) {
	limit := volumeSizesLimit
	volumeSizesLimit = 100 * time.Millisecond
	defer func() { volumeSizesLimit = limit }()
	w := newWorld(t)
	w.docker.df = func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }
	unit := aUnit(uuid.New(), "1")
	unit.VolumeID = new(uuid.New())
	w.node.State.Units[unit.Key] = unitRecord{}
	ended := make(chan struct{})
	go func() {
		w.node.MeasureVolumes(&proto.Desired{Units: []proto.Unit{unit}})
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("still measuring")
	}
}
