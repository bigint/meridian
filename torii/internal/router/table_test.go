package router

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestTableSwapReplacesTarget(t *testing.T) {
	tb := NewTable()
	svc := Service{Name: "shop-web", Target: "a:3000", Hosts: []string{"shop.example.com"}}
	if old := tb.Swap(svc); old != nil {
		t.Fatalf("first swap returned %v, want nil", old)
	}
	first, _ := lookupTarget(t, tb, "shop.example.com")
	svc.Target = "b:3000"
	old := tb.Swap(svc)
	if old == nil || old != first || old.Addr != "a:3000" {
		t.Fatalf("old = %+v, want the a:3000 target", old)
	}
	s, tg, ok := tb.Lookup("Shop.Example.com:443")
	if !ok || tg.Addr != "b:3000" || s.Name != "shop-web" {
		t.Fatalf("lookup = %+v %+v %v", s, tg, ok)
	}
}

func lookupTarget(t *testing.T, tb *Table, host string) (*Target, Service) {
	t.Helper()
	s, tg, ok := tb.Lookup(host)
	if !ok {
		t.Fatalf("host %q not found", host)
	}
	return tg, s
}

func TestTableHostMovesBetweenServices(t *testing.T) {
	tb := NewTable()
	tb.Swap(Service{Name: "one", Target: "a:1", Hosts: []string{"x.test", "y.test"}})
	tb.Swap(Service{Name: "two", Target: "b:1", Hosts: []string{"x.test"}})
	s, _, ok := tb.Lookup("x.test")
	if !ok || s.Name != "two" {
		t.Fatalf("x.test -> %+v %v", s, ok)
	}
	s, _, ok = tb.Lookup("y.test")
	if !ok || s.Name != "one" {
		t.Fatalf("y.test -> %+v %v", s, ok)
	}
	for _, sv := range tb.Services() {
		if sv.Name == "one" && len(sv.Hosts) != 1 {
			t.Fatalf("service one still lists moved host: %v", sv.Hosts)
		}
	}
}

func TestTableRemoveServicesTLSHosts(t *testing.T) {
	tb := NewTable()
	tb.Swap(Service{Name: "b", Target: "b:1", Hosts: []string{"b.test"}, TLS: true})
	tb.Swap(Service{Name: "a", Target: "a:1", Hosts: []string{"A.test", "a2.test"}, TLS: true})
	tb.Swap(Service{Name: "c", Target: "c:1", Hosts: []string{"c.test"}})
	svcs := tb.Services()
	if len(svcs) != 3 || svcs[0].Name != "a" || svcs[2].Name != "c" {
		t.Fatalf("services = %+v", svcs)
	}
	hosts := tb.TLSHosts()
	want := []string{"a.test", "a2.test", "b.test"}
	if len(hosts) != 3 || hosts[0] != want[0] || hosts[1] != want[1] || hosts[2] != want[2] {
		t.Fatalf("tls hosts = %v", hosts)
	}
	old, ok := tb.Remove("a")
	if !ok || old.Addr != "a:1" {
		t.Fatalf("remove = %+v %v", old, ok)
	}
	if _, _, ok := tb.Lookup("a.test"); ok {
		t.Fatal("removed host still resolves")
	}
	if _, ok := tb.Remove("a"); ok {
		t.Fatal("second remove succeeded")
	}
}

func TestTargetDrain(t *testing.T) {
	tg := &Target{Addr: "a:1"}
	if err := tg.Drain(context.Background()); err != nil {
		t.Fatal(err)
	}
	release := tg.Acquire()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := tg.Drain(ctx); err == nil {
		t.Fatal("drain returned nil while held")
	}
	done := make(chan error, 1)
	go func() { done <- tg.Drain(context.Background()) }()
	time.Sleep(10 * time.Millisecond)
	release()
	release() // idempotent
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("drain did not finish after release")
	}
}

func TestAcquireNeverReturnsDrainedTarget(t *testing.T) {
	tb := NewTable()
	tb.Swap(Service{Name: "s", Target: "t0:1", Hosts: []string{"s.test"}})
	var drained sync.Map
	var bad atomic.Int64
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				_, tg, release, ok := tb.Acquire("s.test")
				if !ok {
					bad.Add(1)
					continue
				}
				if _, d := drained.Load(tg); d {
					bad.Add(1)
				}
				runtime.Gosched()
				if _, d := drained.Load(tg); d {
					bad.Add(1)
				}
				release()
			}
		}()
	}
	for i := 1; i <= 2000; i++ {
		old := tb.Swap(Service{Name: "s", Target: fmt.Sprintf("t%d:1", i), Hosts: []string{"s.test"}})
		if err := old.Drain(context.Background()); err != nil {
			t.Fatal(err)
		}
		drained.Store(old, true)
	}
	close(stop)
	wg.Wait()
	if n := bad.Load(); n != 0 {
		t.Fatalf("%d acquisitions on a drained target", n)
	}
}
