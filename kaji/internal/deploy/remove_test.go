package deploy

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/bigint/meridian/kaji/internal/docker"
)

func removeHostOptions() Options {
	return Options{ToriiImage: toriiImage, Holder: "node"}
}

// shopWithAccessory puts web v1 running, web v0 stopped and an accessory on f.
func shopWithAccessory(f *fakeDocker, destination string) {
	cfg := runCfg("h1")
	cfg.Destination = destination
	f.add(docker.Container{Name: ContainerName("shop", "web", destination, "v1"), State: "running",
		Labels: Labels("shop", "web", destination, "v1")})
	f.add(docker.Container{Name: ContainerName("shop", "web", destination, "v0"), State: "exited",
		Labels: Labels("shop", "web", destination, "v0")})
	f.add(docker.Container{Name: "shop-db", State: "running",
		Labels: map[string]string{"service": "shop"}})
}

func TestRemoveHostRemovesAppNotAccessories(t *testing.T) {
	f := newFake()
	shopWithAccessory(f, "")

	if err := RemoveHost(context.Background(), f, "shop", "", removeHostOptions()); err != nil {
		t.Fatal(err)
	}
	if len(f.execs) != 1 || !slices.Equal(f.execs[0], []string{"torii", "remove", "shop-web"}) {
		t.Fatalf("execs %q", f.execs)
	}
	for _, name := range []string{"shop-web-v1", "shop-web-v0"} {
		if _, ok := f.get(name); ok {
			t.Fatalf("%s left behind", name)
		}
	}
	if c, ok := f.get("shop-db"); !ok || c.State != "running" {
		t.Fatalf("accessory touched: %+v %v", c, ok)
	}
	if _, ok := f.get("kaji-lock-shop"); ok {
		t.Fatal("lock left behind")
	}
	calls := f.Calls()
	inOrder(t, calls, "Create kaji-lock-shop", "Exec torii torii remove shop-web", "Stop shop-web-v1", "Remove shop-web-v1", "Remove kaji-lock-shop")
	if calls[len(calls)-1] != "Remove kaji-lock-shop" {
		t.Fatalf("lock not removed last:\n%s", strings.Join(calls, "\n"))
	}
}

func TestRemoveHostIgnoresToriiNotFound(t *testing.T) {
	f := newFake()
	shopWithAccessory(f, "")
	f.exec = func(string, []string) (int, string, error) { return 1, "torii: no service \"shop-web\"\n", nil }
	if err := RemoveHost(context.Background(), f, "shop", "", removeHostOptions()); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.get("shop-web-v1"); ok {
		t.Fatal("container left behind")
	}
}

func TestRemoveHostOtherDestinationUntouched(t *testing.T) {
	f := newFake()
	shopWithAccessory(f, "staging")

	if err := RemoveHost(context.Background(), f, "shop", "", removeHostOptions()); err != nil {
		t.Fatal(err)
	}
	if len(f.execs) != 0 {
		t.Fatalf("execs %q", f.execs)
	}
	for _, name := range []string{"shop-web-staging-v1", "shop-web-staging-v0"} {
		if _, ok := f.get(name); !ok {
			t.Fatalf("%s removed", name)
		}
	}
}

func TestRemoveHostLockHeld(t *testing.T) {
	f := newFake()
	shopWithAccessory(f, "")
	f.add(docker.Container{Name: "kaji-lock-shop", State: "created",
		Labels: map[string]string{"meridian.lock.holder": "ci-123", "meridian.lock.since": "2026-12-01T10:00:00Z"}})

	err := RemoveHost(context.Background(), f, "shop", "", removeHostOptions())
	if err == nil || !strings.Contains(err.Error(), "ci-123") {
		t.Fatalf("err = %v", err)
	}
	if len(f.execs) != 0 {
		t.Fatalf("execs %q", f.execs)
	}
	for _, name := range []string{"shop-web-v1", "shop-web-v0", "kaji-lock-shop"} {
		if _, ok := f.get(name); !ok {
			t.Fatalf("%s removed", name)
		}
	}
}

func TestRemoveHostToriiErrorFails(t *testing.T) {
	f := newFake()
	shopWithAccessory(f, "")
	f.exec = func(string, []string) (int, string, error) {
		return 1, "torii: gave up waiting for another change: context deadline exceeded\n", nil
	}
	err := RemoveHost(context.Background(), f, "shop", "", removeHostOptions())
	if err == nil || !strings.Contains(err.Error(), "gave up waiting") {
		t.Fatalf("err = %v", err)
	}
	if _, ok := f.get("shop-web-v1"); !ok {
		t.Fatal("container removed after a failed torii remove")
	}
	if _, ok := f.get("kaji-lock-shop"); ok {
		t.Fatal("lock left behind")
	}
}
