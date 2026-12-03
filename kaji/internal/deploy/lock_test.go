package deploy

import (
	"context"
	"testing"

	"github.com/bigint/meridian/kaji/docker"
)

func TestReleaseLocksHeldBy(t *testing.T) {
	ctx := context.Background()
	f := newFake()
	f.add(docker.Container{Name: LockName("shop", ""), State: "created",
		Labels: map[string]string{LockHolderLabel: "kaji-node@n1"}})
	f.add(docker.Container{Name: LockName("new", "staging"), State: "created",
		Labels: map[string]string{LockHolderLabel: "kaji-node@n1"}})
	f.add(docker.Container{Name: LockName("blog", ""), State: "created",
		Labels: map[string]string{LockHolderLabel: "ci@x"}})

	n, err := ReleaseLocksHeldBy(ctx, f, "kaji-node@n1")
	if err != nil || n != 2 {
		t.Fatalf("released %d, err %v", n, err)
	}
	for _, name := range []string{LockName("shop", ""), LockName("new", "staging")} {
		if _, ok := f.get(name); ok {
			t.Errorf("%s kept", name)
		}
	}
	if _, ok := f.get(LockName("blog", "")); !ok {
		t.Error("someone else's lock removed")
	}
}
