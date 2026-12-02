package deploy

import (
	"context"
	"testing"

	"github.com/bigint/meridian/kaji/internal/docker"
)

func TestReleaseLockHeldBy(t *testing.T) {
	ctx := context.Background()
	f := newFake()
	f.add(docker.Container{Name: LockName("shop", "production"), State: "created",
		Labels: map[string]string{lockHolderLabel: "kaji-node@n1"}})
	f.add(docker.Container{Name: LockName("blog", ""), State: "created",
		Labels: map[string]string{lockHolderLabel: "ci@x"}})

	released, err := ReleaseLockHeldBy(ctx, f, "shop", "production", "kaji-node@n1")
	if err != nil || !released {
		t.Fatalf("own lock: released=%v err=%v", released, err)
	}
	if _, ok := f.get(LockName("shop", "production")); ok {
		t.Fatal("own lock still there")
	}

	released, err = ReleaseLockHeldBy(ctx, f, "blog", "", "kaji-node@n1")
	if err != nil || released {
		t.Fatalf("other's lock: released=%v err=%v", released, err)
	}
	if _, ok := f.get(LockName("blog", "")); !ok {
		t.Fatal("someone else's lock was removed")
	}

	released, err = ReleaseLockHeldBy(ctx, f, "ghost", "", "kaji-node@n1")
	if err != nil || released {
		t.Fatalf("missing lock: released=%v err=%v", released, err)
	}
}
