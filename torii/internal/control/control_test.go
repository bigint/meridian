package control

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bigint/meridian/torii/internal/router"
	"github.com/bigint/meridian/torii/internal/state"
)

func shortDir(t *testing.T) string {
	t.Helper()
	d, err := os.MkdirTemp("", "t")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	return d
}

func startServer(t *testing.T, table *router.Table, statePath string) *Client {
	t.Helper()
	sock := filepath.Join(shortDir(t), "s.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: NewServer(table, statePath)}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return Dial(sock)
}

func backend(t *testing.T, code int) string {
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(code) }))
	t.Cleanup(b.Close)
	return strings.TrimPrefix(b.URL, "http://")
}

func req(target string) DeployRequest {
	return DeployRequest{Target: target, Hosts: []string{"shop.test"}, HealthPath: "up",
		HealthTimeout: "300ms", DrainTimeout: "200ms"}
}

func TestControlDeployListRemove(t *testing.T) {
	table := router.NewTable()
	c := startServer(t, table, filepath.Join(shortDir(t), "state.json"))
	ctx := context.Background()
	be := backend(t, 200)

	if err := c.Deploy(ctx, "shop-web-production", req(be)); err != nil {
		t.Fatal(err)
	}
	svcs, err := c.List(ctx)
	if err != nil || len(svcs) != 1 || svcs[0].Name != "shop-web-production" || svcs[0].Target != be {
		t.Fatalf("list: %v %v", svcs, err)
	}
	if err := c.Remove(ctx, "shop-web-production"); err != nil {
		t.Fatal(err)
	}
	svcs, err = c.List(ctx)
	if err != nil || len(svcs) != 0 {
		t.Fatalf("list after remove: %v %v", svcs, err)
	}
	if err := c.Remove(ctx, "shop-web-production"); err == nil {
		t.Fatal("want 404 error")
	}
}

func TestControlDeployUnhealthy(t *testing.T) {
	c := startServer(t, router.NewTable(), filepath.Join(shortDir(t), "state.json"))
	r := req(backend(t, 500))
	r.HealthTimeout = "100ms"
	err := c.Deploy(context.Background(), "shop-web", r)
	if err == nil || !strings.Contains(err.Error(), "health") {
		t.Fatalf("err = %v", err)
	}
	if svcs, _ := c.List(context.Background()); len(svcs) != 0 {
		t.Fatalf("unhealthy deploy registered: %v", svcs)
	}
}

func TestControlValidation(t *testing.T) {
	c := startServer(t, router.NewTable(), filepath.Join(shortDir(t), "state.json"))
	ctx := context.Background()
	be := backend(t, 200)
	bad := req(be)
	bad.Target = ""
	noHosts := req(be)
	noHosts.Hosts = nil
	badDur := req(be)
	badDur.HealthTimeout = "soon"
	badDrain := req(be)
	badDrain.DrainTimeout = "-1s"
	for name, r := range map[string]DeployRequest{"target": bad, "hosts": noHosts, "dur": badDur, "drain": badDrain} {
		if err := c.Deploy(ctx, "shop-web", r); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	if err := c.Deploy(ctx, "Bad_Name", req(be)); err == nil {
		t.Error("bad name accepted")
	}
	if err := c.Remove(ctx, "Bad_Name"); err == nil {
		t.Error("bad name accepted on remove")
	}
	// A destination may hold underscores, so a service name may too.
	if err := c.Deploy(ctx, "shop-web-eu_west", req(be)); err != nil {
		t.Errorf("underscore destination: %v", err)
	}
	if err := c.Remove(ctx, "shop-web-eu_west"); err != nil {
		t.Errorf("underscore destination on remove: %v", err)
	}
}

func TestStateSurvivesRestart(t *testing.T) {
	path := filepath.Join(shortDir(t), "state.json")
	c := startServer(t, router.NewTable(), path)
	be := backend(t, 200)
	if err := c.Deploy(context.Background(), "shop-web", req(be)); err != nil {
		t.Fatal(err)
	}
	svcs, err := state.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	fresh := router.NewTable()
	Restore(fresh, svcs)
	_, tg, ok := fresh.Lookup("shop.test")
	if !ok || tg.Addr != be {
		t.Fatalf("lookup = %v %v", tg, ok)
	}
}

func TestRemoveDrainsBeforeAnswering(t *testing.T) {
	table := router.NewTable()
	c := startServer(t, table, filepath.Join(shortDir(t), "state.json"))
	be := backend(t, 200)
	if err := c.Deploy(context.Background(), "shop-web", req(be)); err != nil {
		t.Fatal(err)
	}
	_, _, release, _ := table.Acquire("shop.test")
	go func() { time.Sleep(100 * time.Millisecond); release() }()
	start := time.Now()
	if err := c.Remove(context.Background(), "shop-web"); err != nil {
		t.Fatal(err)
	}
	if time.Since(start) < 90*time.Millisecond {
		t.Fatalf("remove returned before drain: %v", time.Since(start))
	}
}

func TestSaveFailureIs500(t *testing.T) {
	dir := shortDir(t)
	blocker := filepath.Join(dir, "f")
	os.WriteFile(blocker, nil, 0o600)
	c := startServer(t, router.NewTable(), filepath.Join(blocker, "state.json"))
	err := c.Deploy(context.Background(), "shop-web", req(backend(t, 200)))
	if err == nil || !strings.Contains(err.Error(), "not persisted") {
		t.Fatalf("err = %v", err)
	}
}

// gated is a backend that fails its health check until open is closed, and
// counts the requests it has seen.
func gated(t *testing.T) (addr string, open chan struct{}, hits *atomic.Int32) {
	open = make(chan struct{})
	hits = new(atomic.Int32)
	b := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		select {
		case <-open:
			w.WriteHeader(200)
		default:
			w.WriteHeader(503)
		}
	}))
	t.Cleanup(b.Close)
	return strings.TrimPrefix(b.URL, "http://"), open, hits
}

func TestQueuedDeployCancelledDoesNotSwitch(t *testing.T) {
	table := router.NewTable()
	c := startServer(t, table, filepath.Join(shortDir(t), "state.json"))

	slowAddr, open, _ := gated(t)
	slow := req(slowAddr)
	slow.HealthTimeout = "10s"
	first := make(chan error, 1)
	go func() { first <- c.Deploy(context.Background(), "shop-web", slow) }()
	time.Sleep(100 * time.Millisecond) // first now holds the lock

	queuedAddr, queuedOpen, queuedHits := gated(t)
	close(queuedOpen)
	queued := req(queuedAddr)
	queued.Hosts = []string{"blog.test"}
	ctx, cancel := context.WithCancel(context.Background())
	second := make(chan error, 1)
	go func() { second <- c.Deploy(ctx, "blog-web", queued) }()
	time.Sleep(100 * time.Millisecond) // second is queued behind first
	cancel()
	if err := <-second; err == nil {
		t.Fatal("cancelled deploy reported success")
	}

	close(open)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // room for a wrongly surviving request
	if n := queuedHits.Load(); n != 0 {
		t.Fatalf("cancelled deploy health-checked its target %d times", n)
	}
	if _, _, ok := table.Lookup("blog.test"); ok {
		t.Fatal("cancelled deploy switched")
	}
	if svcs, _ := c.List(context.Background()); len(svcs) != 1 || svcs[0].Name != "shop-web" {
		t.Fatalf("services = %v", svcs)
	}
}

func TestDrainDoesNotBlockOtherDeploys(t *testing.T) {
	table := router.NewTable()
	c := startServer(t, table, filepath.Join(shortDir(t), "state.json"))
	ctx := context.Background()
	if err := c.Deploy(ctx, "shop-web", req(backend(t, 200))); err != nil {
		t.Fatal(err)
	}
	// Hold a request on the old target so the redeploy's drain waits.
	_, _, release, _ := table.Acquire("shop.test")
	defer release()
	redeploy := req(backend(t, 200))
	redeploy.DrainTimeout = "10s"
	draining := make(chan error, 1)
	go func() { draining <- c.Deploy(ctx, "shop-web", redeploy) }()
	time.Sleep(100 * time.Millisecond) // redeploy has swapped and is draining

	other := req(backend(t, 200))
	other.Hosts = []string{"blog.test"}
	start := time.Now()
	if err := c.Deploy(ctx, "blog-web", other); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("other service's deploy waited %v behind a drain", d)
	}
	select {
	case err := <-draining:
		t.Fatalf("redeploy answered before its drain finished: %v", err)
	default:
	}
	release()
	if err := <-draining; err != nil {
		t.Fatal(err)
	}
}

func TestLockWaitEndsWithContext(t *testing.T) {
	s := &server{sem: make(chan struct{}, 1)}
	if err := s.lock(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := s.lock(ctx); err == nil {
		t.Fatal("got the lock while it was held")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("waiter returned after %v", d)
	}
	done, stop := context.WithCancel(context.Background())
	stop()
	s.unlock()
	if err := s.lock(done); err == nil {
		t.Fatal("a caller whose context has ended took the free lock")
	}
	if err := s.lock(context.Background()); err != nil {
		t.Fatalf("lock leaked: %v", err)
	}
}
