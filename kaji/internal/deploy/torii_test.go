package deploy

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/docker"
)

func TestToriiUpgradeSkipsCurrent(t *testing.T) {
	cfg := runCfg("web1")
	c := newCluster("web1")
	f := c.fakes["web1"]
	f.images[toriiImage] = "sha256:cur"
	f.add(docker.Container{Name: "torii", Image: toriiImage, ImageID: "sha256:cur", State: "running"})
	var out bytes.Buffer
	if err := ToriiUpgrade(context.Background(), cfg, c.options(&out)); err != nil {
		t.Fatal(err)
	}
	for _, call := range f.Calls() {
		if strings.HasPrefix(call, "Stop") || strings.HasPrefix(call, "Remove") || strings.HasPrefix(call, "Create") {
			t.Fatalf("touched torii: %s", call)
		}
	}
	if strings.Contains(out.String(), "pause") {
		t.Fatalf("warned about a pause for nothing: %s", out.String())
	}
}

func TestToriiUpgradeReplacesOldImage(t *testing.T) {
	cfg := runCfg("web1")
	c := newCluster("web1")
	f := c.fakes["web1"]
	old := f.add(docker.Container{Name: "torii", Image: "ghcr.io/bigint/meridian-torii:0.9.0", ImageID: "sha256:old", State: "running"})
	var out bytes.Buffer
	if err := ToriiUpgrade(context.Background(), cfg, c.options(&out)); err != nil {
		t.Fatal(err)
	}
	cur, ok := f.get("torii")
	if !ok || cur.ID == old.ID || cur.State != "running" || cur.Image != toriiImage {
		t.Fatalf("torii: %+v", cur)
	}
	inOrder(t, f.Calls(), "Pull "+toriiImage, "Stop torii", "Remove torii", "Create torii", "Start torii")
	s := f.specs["torii"]
	if !slices.Equal(s.Ports, []string{"80:80", "443:443"}) ||
		!slices.Equal(s.Volumes, []string{"torii_state:/var/lib/torii", "torii_run:/run/torii"}) || s.Network != "meridian" {
		t.Fatalf("spec: %+v", s)
	}
	if !strings.Contains(out.String(), "traffic on this host pauses") {
		t.Fatalf("no pause warning: %s", out.String())
	}
}

func TestToriiUpgradeCreatesMissing(t *testing.T) {
	cfg := runCfg("web1")
	c := newCluster("web1")
	if err := ToriiUpgrade(context.Background(), cfg, c.options(nil)); err != nil {
		t.Fatal(err)
	}
	if cur, ok := c.fakes["web1"].get("torii"); !ok || cur.State != "running" {
		t.Fatalf("torii: %+v %v", cur, ok)
	}
}

func TestToriiUpgradeEveryHostAndErrors(t *testing.T) {
	cfg := runCfg("web1", "web2")
	c := newCluster("web1") // web2 is unreachable
	err := ToriiUpgrade(context.Background(), cfg, c.options(nil))
	if err == nil || !strings.HasPrefix(err.Error(), "web2: ") {
		t.Fatalf("err: %v", err)
	}
	if _, ok := c.fakes["web1"].get("torii"); !ok {
		t.Fatal("web1 not upgraded")
	}
}

func TestToriiUpgradeTakesNoLock(t *testing.T) {
	cfg := runCfg("web1")
	c := newCluster("web1")
	if err := ToriiUpgrade(context.Background(), cfg, c.options(nil)); err != nil {
		t.Fatal(err)
	}
	if count(c.fakes["web1"].Calls(), "Create kaji-lock") != 0 {
		t.Fatal("took a lock")
	}
}

func TestToriiUpgradeParallelLimit(t *testing.T) {
	var hosts []string
	for i := range 25 {
		hosts = append(hosts, fmt.Sprintf("h%02d", i))
	}
	cfg := runCfg(hosts...)
	c := newCluster(hosts...)
	o := c.options(nil)
	o.Parallel = 10
	var active, peak atomic.Int32
	connect := o.Connect
	o.Connect = func(ctx context.Context, host string) (Docker, func() error, error) {
		n := active.Add(1)
		for {
			p := peak.Load()
			if n <= p || peak.CompareAndSwap(p, n) {
				break
			}
		}
		time.Sleep(5 * time.Millisecond)
		d, closeFn, err := connect(ctx, host)
		if err != nil {
			active.Add(-1)
			return nil, nil, err
		}
		return d, func() error { active.Add(-1); return closeFn() }, nil
	}
	if err := ToriiUpgrade(context.Background(), cfg, o); err != nil {
		t.Fatal(err)
	}
	if p := peak.Load(); p > 10 || p < 2 {
		t.Fatalf("peak %d", p)
	}
	if len(c.connects) != 25 {
		t.Fatalf("%d connects", len(c.connects))
	}
}
