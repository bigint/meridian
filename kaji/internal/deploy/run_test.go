package deploy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/docker"
)

const toriiImage = "ghcr.io/bigint/meridian-torii:1.0.0"

func runCfg(hosts ...string) *appconfig.Config {
	return &appconfig.Config{
		App:   "shop",
		Image: "registry.example.com/shop",
		Roles: []appconfig.Role{
			{
				Name: "web", Hosts: hosts, Port: 3000,
				HTTP: &appconfig.HTTP{
					Hosts: []string{"shop.example.com"}, TLS: true,
					HealthPath: "/up", HealthTimeout: 30 * time.Second,
				},
				Env: appconfig.Env{Clear: map[string]string{"ROLE": "web"}},
			},
			{
				Name: "worker", Hosts: hosts, Cmd: []string{"bin/jobs"},
				Env: appconfig.Env{Clear: map[string]string{"ROLE": "worker"}, Secret: []string{"WORKER_TOKEN"}},
			},
		},
		Env: appconfig.Env{
			Clear:  map[string]string{"RAILS_ENV": "production", "ROLE": "app"},
			Secret: []string{"SECRET_KEY_BASE"},
		},
		Registry: appconfig.Registry{Server: "registry.example.com", Username: "bot", Password: "REGISTRY_PASSWORD"},
		Volumes:  []string{"data:/data"},
		Labels:   map[string]string{"team": "shop", "service": "bogus"},
	}
}

var secrets = map[string]string{
	"SECRET_KEY_BASE":   "skb",
	"WORKER_TOKEN":      "wt",
	"REGISTRY_PASSWORD": "pw",
}

type cluster struct {
	mu       sync.Mutex
	fakes    map[string]*fakeDocker
	connects []string
	closed   map[string]int
}

func newCluster(hosts ...string) *cluster {
	c := &cluster{fakes: map[string]*fakeDocker{}, closed: map[string]int{}}
	for _, h := range hosts {
		c.fakes[h] = newFake()
	}
	return c
}

func (c *cluster) options(out *bytes.Buffer) Options {
	o := Options{
		Version:    "v2",
		ToriiImage: toriiImage,
		Holder:     "ci-7",
		Getenv:     func(k string) string { return secrets[k] },
		Settle:     time.Millisecond,
		Connect: func(_ context.Context, host string) (Docker, func() error, error) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.connects = append(c.connects, host)
			f, ok := c.fakes[host]
			if !ok {
				return nil, nil, fmt.Errorf("no route to %s", host)
			}
			return f, func() error {
				c.mu.Lock()
				defer c.mu.Unlock()
				c.closed[host]++
				return nil
			}, nil
		},
	}
	if out != nil {
		o.Out = out
	}
	return o
}

// oldVersion puts a running v1 of every role on f and returns them by role.
func oldVersion(f *fakeDocker, cfg *appconfig.Config) map[string]docker.Container {
	out := map[string]docker.Container{}
	for _, r := range cfg.Roles {
		out[r.Name] = f.add(docker.Container{
			Name:    ContainerName(cfg.App, r.Name, cfg.Destination, "v1"),
			Image:   cfg.Image + ":v1",
			ImageID: "sha256:old",
			State:   "running",
			Labels:  Labels(cfg.App, r.Name, cfg.Destination, "v1"),
			Created: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC),
		})
	}
	return out
}

func indexOf(t *testing.T, calls []string, call string) int {
	t.Helper()
	i := slices.Index(calls, call)
	if i < 0 {
		t.Fatalf("no call %q in\n%s", call, strings.Join(calls, "\n"))
	}
	return i
}

func inOrder(t *testing.T, calls []string, want ...string) {
	t.Helper()
	last := -1
	for _, w := range want {
		i := indexOf(t, calls, w)
		if i <= last {
			t.Fatalf("call %q out of order in\n%s", w, strings.Join(calls, "\n"))
		}
		last = i
	}
}

// deployExecs is the torii deploy execs run on f.
func deployExecs(f *fakeDocker) [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out [][]string
	for _, cmd := range f.execs {
		if len(cmd) > 1 && cmd[0] == "torii" && cmd[1] == "deploy" {
			out = append(out, cmd)
		}
	}
	return out
}

func count(calls []string, prefix string) int {
	n := 0
	for _, c := range calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func TestRunMissingSecrets(t *testing.T) {
	cfg := runCfg("h1")
	c := newCluster("h1")
	o := c.options(nil)
	o.Getenv = func(k string) string {
		if k == "REGISTRY_PASSWORD" {
			return "pw"
		}
		return ""
	}
	err := Run(context.Background(), cfg, o)
	if err == nil || err.Error() != "missing secrets: SECRET_KEY_BASE, WORKER_TOKEN" {
		t.Fatalf("err = %v", err)
	}
	if len(c.connects) != 0 {
		t.Fatalf("connected to %v", c.connects)
	}
}

func TestRunHappyPath(t *testing.T) {
	cfg := runCfg("h1", "h2")
	c := newCluster("h1", "h2")
	old := map[string]map[string]docker.Container{}
	for h, f := range c.fakes {
		old[h] = oldVersion(f, cfg)
	}
	c.fakes["h1"].add(docker.Container{Name: "torii", Image: toriiImage, State: "running"})

	var out bytes.Buffer
	if err := Run(context.Background(), cfg, c.options(&out)); err != nil {
		t.Fatal(err)
	}

	for _, h := range []string{"h1", "h2"} {
		f := c.fakes[h]
		calls := f.Calls()
		if c.closed[h] != 1 {
			t.Fatalf("%s closed %d times", h, c.closed[h])
		}
		inOrder(t, calls,
			"Pull "+toriiImage,
			"Create kaji-lock-shop",
			"EnsureNetwork meridian",
			"Inspect torii",
			"Pull registry.example.com/shop:v2",
			"ImageID registry.example.com/shop:v2",
			"Create shop-web-v2",
			"Start shop-web-v2",
			"Stop shop-web-v1",
			"Create shop-worker-v2",
			"Start shop-worker-v2",
			"Stop shop-worker-v1",
			"Remove kaji-lock-shop",
		)
		if calls[len(calls)-1] != "Remove kaji-lock-shop" {
			t.Fatalf("%s: lock not removed last:\n%s", h, strings.Join(calls, "\n"))
		}
		if _, ok := f.get("kaji-lock-shop"); ok {
			t.Fatalf("%s: lock left behind", h)
		}
		if count(calls, "Start kaji-lock") != 0 {
			t.Fatalf("%s: lock started", h)
		}

		// Torii is created only where it was missing.
		creates := count(calls, "Create torii")
		if (h == "h1") != (creates == 0) {
			t.Fatalf("%s: %d torii creates", h, creates)
		}
		if h == "h2" {
			s := f.specs["torii"]
			if s.Image != toriiImage || s.Network != "meridian" || len(s.Labels) != 0 ||
				!slices.Equal(s.Ports, []string{"80:80", "443:443"}) ||
				!slices.Equal(s.Volumes, []string{"torii_state:/var/lib/torii", "torii_run:/run/torii"}) {
				t.Fatalf("torii spec %+v", s)
			}
			inOrder(t, calls, "Create torii", "Start torii", "Pull registry.example.com/shop:v2")
		}

		auth := f.pulls["registry.example.com/shop:v2"]
		if auth == nil || *auth != (docker.RegistryAuth{Server: "registry.example.com", Username: "bot", Password: "pw"}) {
			t.Fatalf("%s: auth %+v", h, auth)
		}

		lock := f.specs["kaji-lock-shop"]
		if lock.Image != toriiImage || lock.Network != "" || !slices.Equal(lock.Cmd, []string{"true"}) ||
			lock.Labels["meridian.lock.holder"] != "ci-7" {
			t.Fatalf("lock spec %+v", lock)
		}
		if _, err := time.Parse(time.RFC3339, lock.Labels["meridian.lock.since"]); err != nil {
			t.Fatalf("lock since: %v", err)
		}

		web := f.specs["shop-web-v2"]
		wantLabels := Labels("shop", "web", "", "v2")
		wantLabels["team"] = "shop"
		wantLabels[SpecHashLabel] = specHash(web)
		if !maps.Equal(web.Labels, wantLabels) {
			t.Fatalf("web labels %v", web.Labels)
		}
		if web.Image != "registry.example.com/shop:v2" || web.Network != "meridian" ||
			!slices.Equal(web.Volumes, []string{"data:/data"}) || web.Cmd != nil {
			t.Fatalf("web spec %+v", web)
		}
		if !slices.Equal(web.Env, []string{"RAILS_ENV=production", "ROLE=web", "SECRET_KEY_BASE=skb"}) {
			t.Fatalf("web env %v", web.Env)
		}
		worker := f.specs["shop-worker-v2"]
		if !slices.Equal(worker.Env, []string{"RAILS_ENV=production", "ROLE=worker", "SECRET_KEY_BASE=skb", "WORKER_TOKEN=wt"}) {
			t.Fatalf("worker env %v", worker.Env)
		}
		if !slices.Equal(worker.Cmd, []string{"bin/jobs"}) {
			t.Fatalf("worker cmd %v", worker.Cmd)
		}

		newWeb, _ := f.get("shop-web-v2")
		want := []string{"torii", "deploy", "shop-web", "--target", newWeb.ID[:12] + ":3000",
			"--host", "shop.example.com", "--tls", "--health-path", "/up", "--health-timeout", "30s",
			"--wait", "1m15s"} // health_timeout + 60s exec bound, less 15s
		if execs := deployExecs(f); len(execs) != 1 || !slices.Equal(execs[0], want) {
			t.Fatalf("%s: execs %q", h, f.execs)
		}
		inOrder(t, calls, "Start shop-web-v2", "Exec torii "+strings.Join(want, " "), "Stop shop-web-v1")

		for _, r := range []string{"web", "worker"} {
			o, _ := f.get(old[h][r].Name)
			if o.State != "exited" {
				t.Fatalf("%s: old %s is %s", h, r, o.State)
			}
		}
	}
	for _, line := range []string{"h1: pulled registry.example.com/shop:v2", "h2: started shop-web-v2", "h1: done", "h2: done"} {
		if !strings.Contains(out.String(), line+"\n") {
			t.Fatalf("output lacks %q:\n%s", line, out.String())
		}
	}
}

func TestRunNoRegistryServerPullsWithoutAuth(t *testing.T) {
	cfg := runCfg("h1")
	cfg.Registry = appconfig.Registry{}
	c := newCluster("h1")
	if err := Run(context.Background(), cfg, c.options(nil)); err != nil {
		t.Fatal(err)
	}
	if a, ok := c.fakes["h1"].pulls["registry.example.com/shop:v2"]; !ok || a != nil {
		t.Fatalf("auth %+v %v", a, ok)
	}
}

func TestRunPullsByDigest(t *testing.T) {
	cfg := runCfg("h1")
	c := newCluster("h1")
	o := c.options(nil)
	o.Digest = "sha256:abc"
	if err := Run(context.Background(), cfg, o); err != nil {
		t.Fatal(err)
	}
	f := c.fakes["h1"]
	if _, ok := f.pulls["registry.example.com/shop@sha256:abc"]; !ok {
		t.Fatalf("pulls = %v, want registry.example.com/shop@sha256:abc", f.pulls)
	}
	if _, ok := f.pulls["registry.example.com/shop:v2"]; ok {
		t.Fatal("pulled by the tag, which anyone who can push may move")
	}
}

func TestRunHealthFailureKeepsOld(t *testing.T) {
	cfg := runCfg("h1", "h2")
	c := newCluster("h1", "h2")
	old := oldVersion(c.fakes["h1"], cfg)
	oldVersion(c.fakes["h2"], cfg)
	c.fakes["h1"].exec = func(_ string, cmd []string) (int, string, error) {
		if cmd[1] == "list" {
			return 0, "", nil
		}
		return 1, "health check failed\n", nil
	}

	err := Run(context.Background(), cfg, c.options(nil))
	if err == nil {
		t.Fatal("no error")
	}
	if !strings.HasPrefix(err.Error(), "h1: ") || !strings.Contains(err.Error(), "health check failed") {
		t.Fatalf("err = %q", err)
	}
	if strings.Contains(err.Error(), "h2") {
		t.Fatalf("h2 should have succeeded: %q", err)
	}

	f := c.fakes["h1"]
	calls := f.Calls()
	inOrder(t, calls, "Start shop-web-v2", "Stop shop-web-v2", "Remove shop-web-v2", "Remove kaji-lock-shop")
	if count(calls, "Stop shop-web-v1") != 0 || count(calls, "Stop shop-worker-v1") != 0 {
		t.Fatalf("old stopped:\n%s", strings.Join(calls, "\n"))
	}
	if count(calls, "Create shop-worker-v2") != 0 {
		t.Fatalf("went on after a failed role:\n%s", strings.Join(calls, "\n"))
	}
	if _, ok := f.get("shop-web-v2"); ok {
		t.Fatal("new container left behind")
	}
	if o, _ := f.get(old["web"].Name); o.State != "running" {
		t.Fatalf("old web %s", o.State)
	}
	if _, ok := f.get("kaji-lock-shop"); ok {
		t.Fatal("lock left behind")
	}
	if c.closed["h1"] != 1 {
		t.Fatal("not closed")
	}
}

func TestRunLockHeld(t *testing.T) {
	cfg := runCfg("h1")
	c := newCluster("h1")
	f := c.fakes["h1"]
	since := "2026-12-01T10:00:00Z"
	f.add(docker.Container{Name: "kaji-lock-shop", State: "created",
		Labels: map[string]string{"meridian.lock.holder": "ci-123", "meridian.lock.since": since}})

	err := Run(context.Background(), cfg, c.options(nil))
	if err == nil {
		t.Fatal("no error")
	}
	want := "h1: lock held by ci-123 since " + since + "; run 'kaji lock release' if it is stale"
	if err.Error() != want {
		t.Fatalf("err = %q\nwant  %q", err, want)
	}
	calls := f.Calls()
	if !slices.Equal(calls, []string{"Pull " + toriiImage, "Create kaji-lock-shop", "Inspect kaji-lock-shop"}) {
		t.Fatalf("calls:\n%s", strings.Join(calls, "\n"))
	}
	if _, ok := f.get("kaji-lock-shop"); !ok {
		t.Fatal("someone else's lock removed")
	}
}

func TestRunWorkerMustStayUp(t *testing.T) {
	cfg := runCfg("h1")
	c := newCluster("h1")
	f := c.fakes["h1"]
	old := oldVersion(f, cfg)
	f.startState["shop-worker-v2"] = "exited"

	err := Run(context.Background(), cfg, c.options(nil))
	if err == nil || !strings.HasPrefix(err.Error(), "h1: ") || !strings.Contains(err.Error(), "exited") {
		t.Fatalf("err = %v", err)
	}
	calls := f.Calls()
	inOrder(t, calls, "Start shop-worker-v2", "Inspect shop-worker-v2", "Stop shop-worker-v2", "Remove shop-worker-v2", "Remove kaji-lock-shop")
	if count(calls, "Stop shop-worker-v1") != 0 {
		t.Fatalf("old worker stopped:\n%s", strings.Join(calls, "\n"))
	}
	if o, _ := f.get(old["worker"].Name); o.State != "running" {
		t.Fatal("old worker not running")
	}
	// The web role finished before the worker failed: it stays deployed.
	if w, _ := f.get("shop-web-v2"); w.State != "running" {
		t.Fatalf("web %+v", w)
	}
}

func TestRunWorkerHealthCheck(t *testing.T) {
	defer func(i, d time.Duration) { healthInterval, workerHealthTimeout = i, d }(healthInterval, workerHealthTimeout)
	healthInterval = time.Millisecond

	cfg := runCfg("h1")
	cfg.Roles = cfg.Roles[1:]

	c := newCluster("h1")
	c.fakes["h1"].health["shop-worker-v2"] = []string{"starting", "starting", "healthy"}
	if err := Run(context.Background(), cfg, c.options(nil)); err != nil {
		t.Fatal(err)
	}

	c = newCluster("h1")
	c.fakes["h1"].health["shop-worker-v2"] = []string{"starting", "unhealthy"}
	err := Run(context.Background(), cfg, c.options(nil))
	if err == nil || !strings.Contains(err.Error(), "unhealthy") {
		t.Fatalf("err = %v", err)
	}
	if _, ok := c.fakes["h1"].get("shop-worker-v2"); ok {
		t.Fatal("unhealthy container left behind")
	}

	workerHealthTimeout = 20 * time.Millisecond
	c = newCluster("h1")
	c.fakes["h1"].health["shop-worker-v2"] = []string{"starting"}
	err = Run(context.Background(), cfg, c.options(nil))
	if err == nil || !strings.Contains(err.Error(), "not healthy") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunSameVersionKeepsAndRepointsTorii(t *testing.T) {
	cfg := runCfg("h1")
	c := newCluster("h1")
	f := c.fakes["h1"]
	f.images["registry.example.com/shop:v2"] = "sha256:cur"
	cur := f.add(docker.Container{Name: "shop-web-v2", State: "running", ImageID: "sha256:cur",
		Labels: Labels("shop", "web", "", "v2")})
	stale := f.add(docker.Container{Name: "shop-worker-v2", State: "running", ImageID: "sha256:older",
		Labels: Labels("shop", "worker", "", "v2"), Created: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)})

	if err := Run(context.Background(), cfg, c.options(nil)); err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	if count(calls, "Create shop-web-v2") != 0 {
		t.Fatalf("kept container recreated:\n%s", strings.Join(calls, "\n"))
	}
	if execs := deployExecs(f); len(execs) != 1 || execs[0][4] != cur.ID[:12]+":3000" {
		t.Fatalf("execs %q", f.execs)
	}

	// The worker with the right name but another image is renamed away, by ID.
	var renamed string
	for _, call := range calls {
		if strings.HasPrefix(call, "Rename shop-worker-v2 shop-worker-v2_replaced_") {
			renamed = strings.Fields(call)[2]
		}
	}
	if renamed == "" {
		t.Fatalf("no rename:\n%s", strings.Join(calls, "\n"))
	}
	inOrder(t, calls, "Rename shop-worker-v2 "+renamed, "Create shop-worker-v2", "Start shop-worker-v2", "Stop "+renamed)
	if o, _ := f.get(renamed); o.ID != stale.ID || o.State != "exited" {
		t.Fatalf("renamed %+v", o)
	}
}

func TestRunErrorsSortedByHost(t *testing.T) {
	cfg := runCfg("h3", "h1", "h2")
	c := newCluster("h2")
	err := Run(context.Background(), cfg, c.options(nil))
	if err == nil {
		t.Fatal("no error")
	}
	want := "h1: no route to h1\nh3: no route to h3"
	if err.Error() != want {
		t.Fatalf("err = %q", err)
	}
}

func TestRunParallelLimit(t *testing.T) {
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
	if err := Run(context.Background(), cfg, o); err != nil {
		t.Fatal(err)
	}
	if p := peak.Load(); p > 10 || p < 2 {
		t.Fatalf("peak %d", p)
	}
	if len(c.connects) != 25 {
		t.Fatalf("%d connects", len(c.connects))
	}
}

func TestReleaseLock(t *testing.T) {
	f := newFake()
	f.add(docker.Container{Name: "kaji-lock-shop-production", State: "created"})
	if err := ReleaseLock(context.Background(), f, "shop", "production"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.get("kaji-lock-shop-production"); ok {
		t.Fatal("lock not removed")
	}
	if err := ReleaseLock(context.Background(), f, "shop", "production"); err != nil {
		t.Fatalf("missing lock: %v", err)
	}
	f.fail["Inspect kaji-lock-shop-production"] = errors.New("boom")
	if err := ReleaseLock(context.Background(), f, "shop", "production"); err == nil {
		t.Fatal("inspect error swallowed")
	}
}

// interrupted makes torii deploy fail with a transport error on h1, and torii
// list answer with list (or fail with listErr). It returns the cluster, the
// old containers and the run's error.
// streamClosed is a torii deploy whose exec died: Kaji cannot tell how it ended.
func streamClosed() (int, string, error) { return 0, "", errors.New("ssh: stream closed") }

func interrupted(t *testing.T, list func(newTarget, oldTarget string) string, listErr error) (*cluster, map[string]docker.Container, error) {
	return interruptedBy(t, streamClosed, list, listErr)
}

// interruptedBy runs a deploy whose torii deploy ends with deploy's result,
// with torii list then answering list(newTarget, oldTarget) or listErr.
func interruptedBy(t *testing.T, deploy func() (int, string, error), list func(newTarget, oldTarget string) string, listErr error) (*cluster, map[string]docker.Container, error) {
	t.Helper()
	cfg := runCfg("h1")
	c := newCluster("h1")
	f := c.fakes["h1"]
	old := oldVersion(f, cfg)
	// Torii is already up, so the only torii list is the one after the
	// interruption.
	f.add(docker.Container{Name: "torii", Image: toriiImage, State: "running"})
	f.exec = func(_ string, cmd []string) (int, string, error) {
		switch cmd[1] {
		case "deploy":
			return deploy()
		case "list":
			if listErr != nil {
				return 0, "", listErr
			}
			n, _ := f.get("shop-web-v2")
			return 0, list(n.ID[:12]+":3000", old["web"].ID[:12]+":3000"), nil
		}
		return 0, "", nil
	}
	err := Run(context.Background(), cfg, c.options(nil))
	if err == nil {
		t.Fatal("no error")
	}
	if _, ok := f.get("kaji-lock-shop"); ok {
		t.Fatal("lock left behind")
	}
	if c.closed["h1"] != 1 {
		t.Fatal("not closed")
	}
	calls := f.Calls()
	if count(calls, "Stop shop-web-v1") != 0 || count(calls, "Create shop-worker-v2") != 0 {
		t.Fatalf("went on after an interrupted switch:\n%s", strings.Join(calls, "\n"))
	}
	if o, _ := f.get(old["web"].Name); o.State != "running" {
		t.Fatalf("old web %s", o.State)
	}
	return c, old, err
}

func TestRunInterruptedAfterSwitchKeepsNew(t *testing.T) {
	c, _, err := interrupted(t, func(n, _ string) string {
		return "other-web\tabc:80\tother.example.com\nshop-web\t" + n + "\tshop.example.com tls\n"
	}, nil)
	n, ok := c.fakes["h1"].get("shop-web-v2")
	if !ok || n.State != "running" {
		t.Fatalf("new container discarded: %+v", n)
	}
	want := "h1: deploy interrupted after Torii switched shop-web to " + n.ID[:12] +
		":3000; the new version is serving, old versions were not stopped; rerun to finish"
	if err.Error() != want {
		t.Fatalf("err = %q\nwant  %q", err, want)
	}
}

func TestRunInterruptedBeforeSwitchDiscardsNew(t *testing.T) {
	for name, list := range map[string]func(n, o string) string{
		"old target": func(_, o string) string { return "shop-web\t" + o + "\tshop.example.com tls\n" },
		"absent":     func(_, _ string) string { return "other-web\tabc:80\tother.example.com\n" },
	} {
		t.Run(name, func(t *testing.T) {
			c, _, err := interrupted(t, list, nil)
			if _, ok := c.fakes["h1"].get("shop-web-v2"); ok {
				t.Fatal("new container kept")
			}
			if !strings.Contains(err.Error(), "ssh: stream closed") {
				t.Fatalf("err = %q", err)
			}
		})
	}
}

// --wait can run out while the old target drains, after the swap: Torii
// exits non-zero although the new version is serving, and Kaji must keep it.
func TestRunTimedOutAfterSwitchKeepsNew(t *testing.T) {
	timedOut := func() (int, string, error) {
		return 1, "torii: deploy shop-web timed out after 1m15s (--wait) while draining\n", nil
	}
	c, _, err := interruptedBy(t, timedOut, func(n, _ string) string {
		return "shop-web\t" + n + "\tshop.example.com tls\n"
	}, nil)
	f := c.fakes["h1"]
	n, ok := f.get("shop-web-v2")
	if !ok || n.State != "running" {
		t.Fatalf("live container discarded: %+v", n)
	}
	if !strings.Contains(err.Error(), "deploy interrupted after Torii switched shop-web to "+n.ID[:12]+":3000") {
		t.Fatalf("err = %q", err)
	}
	if count(f.Calls(), "Stop shop-web-v1") != 0 {
		t.Fatal("old version stopped while it may still be draining")
	}
}

func TestRunInterruptedUnknownKeepsNew(t *testing.T) {
	c, _, err := interrupted(t, nil, errors.New("ssh: connection lost"))
	n, ok := c.fakes["h1"].get("shop-web-v2")
	if !ok || n.State != "running" {
		t.Fatal("new container discarded")
	}
	for _, s := range []string{"outcome unknown", "shop-web-v2", n.ID[:12] + ":3000", "torii list", "ssh: stream closed"} {
		if !strings.Contains(err.Error(), s) {
			t.Fatalf("err %q lacks %q", err, s)
		}
	}
}

func TestRunWaitsForFreshTorii(t *testing.T) {
	defer func(i, d time.Duration) { toriiReadyInterval, toriiReadyTimeout = i, d }(toriiReadyInterval, toriiReadyTimeout)
	toriiReadyInterval, toriiReadyTimeout = time.Millisecond, time.Second

	for name, existing := range map[string]*docker.Container{
		"created": nil,
		"started": {Name: "torii", Image: toriiImage, State: "exited"},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := runCfg("h1")
			c := newCluster("h1")
			f := c.fakes["h1"]
			if existing != nil {
				f.add(*existing)
			}
			var lists atomic.Int32
			f.exec = func(_ string, cmd []string) (int, string, error) {
				if cmd[1] == "list" {
					switch lists.Add(1) {
					case 1:
						return 0, "", errors.New("exec: torii is restarting")
					case 2:
						return 1, "torii control socket: dial unix /run/torii/torii.sock: connect: no such file or directory\n", nil
					}
				}
				return 0, "", nil
			}
			if err := Run(context.Background(), cfg, c.options(nil)); err != nil {
				t.Fatal(err)
			}
			if n := lists.Load(); n != 3 {
				t.Fatalf("torii list ran %d times, want 3", n)
			}
			// The last list (the one that succeeded) comes before any app container.
			calls := f.Calls()
			last := slices.Index(calls, "Create shop-web-v2")
			if last < 0 || count(calls[last:], "Exec torii torii list") != 0 {
				t.Fatalf("deployed before Torii answered:\n%s", strings.Join(calls, "\n"))
			}
			inOrder(t, calls, "Start torii", "Exec torii torii list", "Create shop-web-v2")
		})
	}
}

func TestRunFreshToriiNeverReady(t *testing.T) {
	defer func(i, d time.Duration) { toriiReadyInterval, toriiReadyTimeout = i, d }(toriiReadyInterval, toriiReadyTimeout)
	toriiReadyInterval, toriiReadyTimeout = time.Millisecond, 50*time.Millisecond

	cfg := runCfg("h1")
	c := newCluster("h1")
	f := c.fakes["h1"]
	f.exec = func(string, []string) (int, string, error) { return 1, "no socket\n", nil }
	err := Run(context.Background(), cfg, c.options(nil))
	if err == nil || !strings.Contains(err.Error(), "torii not ready") || !strings.Contains(err.Error(), "no socket") {
		t.Fatalf("err = %v", err)
	}
	if count(f.Calls(), "Create shop-web-v2") != 0 {
		t.Fatal("deployed with Torii not answering")
	}
}

// A registry password ends at its last line, as docker login --password-stdin
// takes it: a secret stored from a file often keeps the file's newline.
func TestRunRegistryPasswordDropsTrailingNewline(t *testing.T) {
	cfg := runCfg("h1")
	c := newCluster("h1")
	o := c.options(nil)
	o.Getenv = func(k string) string {
		if k == "REGISTRY_PASSWORD" {
			return "pw\r\n"
		}
		return secrets[k]
	}
	if err := Run(context.Background(), cfg, o); err != nil {
		t.Fatal(err)
	}
	if a := c.fakes["h1"].pulls["registry.example.com/shop:v2"]; a == nil || a.Password != "pw" {
		t.Fatalf("auth %+v", a)
	}
}

func TestRunLabelsSpecHash(t *testing.T) {
	cfg := runCfg("h1")
	c := newCluster("h1")
	f := c.fakes["h1"]
	f.images["registry.example.com/shop:v2"] = "sha256:cur"
	if err := Run(context.Background(), cfg, c.options(nil)); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"shop-web-v2", "shop-worker-v2"} {
		ctr, ok := f.get(name)
		if !ok {
			t.Fatal(name)
		}
		s := f.specs[name]
		s.Labels = nil
		if got := ctr.Labels[SpecHashLabel]; got == "" || got != specHash(s) {
			t.Fatalf("%s: label %q, want %q", name, got, specHash(s))
		}
	}
}

func TestRunRotatedSecretReplaces(t *testing.T) {
	cfg := runCfg("h1")
	c := newCluster("h1")
	f := c.fakes["h1"]
	f.images["registry.example.com/shop:v2"] = "sha256:cur"
	if err := Run(context.Background(), cfg, c.options(nil)); err != nil {
		t.Fatal(err)
	}
	first, _ := f.get("shop-worker-v2")

	o := c.options(nil)
	o.Getenv = func(k string) string {
		if k == "WORKER_TOKEN" {
			return "rotated"
		}
		return secrets[k]
	}
	if err := Run(context.Background(), cfg, o); err != nil {
		t.Fatal(err)
	}
	if n := count(f.Calls(), "Create shop-worker-v2"); n != 2 {
		t.Fatalf("worker created %d times:\n%s", n, strings.Join(f.Calls(), "\n"))
	}
	if n := count(f.Calls(), "Create shop-web-v2"); n != 1 {
		t.Fatalf("web created %d times", n)
	}
	cur, _ := f.get("shop-worker-v2")
	if cur.ID == first.ID {
		t.Fatal("worker not replaced")
	}
}

func TestRunHostDeploysOneHost(t *testing.T) {
	cfg := runCfg("h1", "h2")
	c := newCluster("h1", "h2")
	for _, f := range c.fakes {
		oldVersion(f, cfg)
	}
	f := c.fakes["h1"]
	f.add(docker.Container{Name: "torii", Image: toriiImage, State: "running"})

	var out bytes.Buffer
	if err := RunHost(context.Background(), cfg, "h1", f, c.options(&out)); err != nil {
		t.Fatal(err)
	}
	calls := f.Calls()
	inOrder(t, calls,
		"Pull "+toriiImage,
		"Create kaji-lock-shop",
		"EnsureNetwork meridian",
		"Inspect torii",
		"Pull registry.example.com/shop:v2",
		"ImageID registry.example.com/shop:v2",
		"Create shop-web-v2",
		"Start shop-web-v2",
		"Stop shop-web-v1",
		"Create shop-worker-v2",
		"Start shop-worker-v2",
		"Stop shop-worker-v1",
		"Remove kaji-lock-shop",
	)
	if calls[len(calls)-1] != "Remove kaji-lock-shop" {
		t.Fatalf("lock not removed last:\n%s", strings.Join(calls, "\n"))
	}
	if !strings.Contains(out.String(), "h1: done\n") {
		t.Fatalf("output:\n%s", out.String())
	}
	if len(c.connects) != 0 {
		t.Fatalf("connected to %v", c.connects)
	}
	if got := c.fakes["h2"].Calls(); len(got) != 0 {
		t.Fatalf("h2 touched:\n%s", strings.Join(got, "\n"))
	}
}

func TestRunHostMissingSecretNamesIt(t *testing.T) {
	cfg := runCfg("h1")
	c := newCluster("h1")
	o := c.options(nil)
	o.Getenv = func(k string) string {
		if k == "SECRET_KEY_BASE" {
			return ""
		}
		return secrets[k]
	}
	err := RunHost(context.Background(), cfg, "h1", c.fakes["h1"], o)
	if err == nil || !strings.Contains(err.Error(), "SECRET_KEY_BASE") {
		t.Fatalf("err = %v", err)
	}
	if got := c.fakes["h1"].Calls(); len(got) != 0 {
		t.Fatalf("docker touched:\n%s", strings.Join(got, "\n"))
	}
}

// splitCfg runs web on h1 and worker (reading WORKER_TOKEN) on h2, with an
// accessory on h3 reading DB_PASSWORD.
func splitCfg() *appconfig.Config {
	cfg := runCfg("h1")
	cfg.Roles[1].Hosts = []string{"h2"}
	cfg.Accessories = []appconfig.Accessory{{
		Name: "db", Image: "postgres:17", Hosts: []string{"h3"},
		Env: appconfig.Env{Secret: []string{"DB_PASSWORD"}},
	}}
	return cfg
}

func TestRunHostReadsOnlyItsRolesSecrets(t *testing.T) {
	cfg := splitCfg()
	c := newCluster("h1")
	f := c.fakes["h1"]
	f.add(docker.Container{Name: "torii", Image: toriiImage, State: "running"})
	o := c.options(nil)
	var read []string
	o.Getenv = func(k string) string {
		read = append(read, k)
		if k == "WORKER_TOKEN" || k == "DB_PASSWORD" {
			return ""
		}
		return secrets[k]
	}
	if err := RunHost(context.Background(), cfg, "h1", f, o); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(read, "WORKER_TOKEN") || slices.Contains(read, "DB_PASSWORD") {
		t.Errorf("read %v: worker and db are not on h1", read)
	}
}

func TestRunHostStillNeedsItsRolesSecrets(t *testing.T) {
	cfg := splitCfg()
	c := newCluster("h2")
	o := c.options(nil)
	o.Getenv = func(k string) string {
		if k == "WORKER_TOKEN" || k == "REGISTRY_PASSWORD" {
			return ""
		}
		return secrets[k]
	}
	err := RunHost(context.Background(), cfg, "h2", c.fakes["h2"], o)
	if err == nil || err.Error() != "missing secrets: REGISTRY_PASSWORD, WORKER_TOKEN" {
		t.Fatalf("err = %v", err)
	}
}

func TestRunReportsEveryMissingSecret(t *testing.T) {
	cfg := splitCfg()
	c := newCluster("h1", "h2")
	o := c.options(nil)
	o.Getenv = func(string) string { return "" }
	err := Run(context.Background(), cfg, o)
	if err == nil || err.Error() != "missing secrets: DB_PASSWORD, REGISTRY_PASSWORD, SECRET_KEY_BASE, WORKER_TOKEN" {
		t.Fatalf("err = %v", err)
	}
}

func TestRunRefusesStar(t *testing.T) {
	cfg := runCfg(appconfig.AllNodes)
	c := newCluster("h1")
	err := Run(context.Background(), cfg, c.options(nil))
	if want := `hosts: ["*"] is for kaji node; Meridian expands it`; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want %q", err, want)
	}
	if len(c.connects) != 0 {
		t.Errorf("connected to %v", c.connects)
	}
}

func TestRunHostStarRole(t *testing.T) {
	cfg := runCfg(appconfig.AllNodes)
	f := newFake()
	o := newCluster().options(nil)
	if err := RunHost(context.Background(), cfg, "n1", f, o); err != nil {
		t.Fatal(err)
	}
	if n := len(deployExecs(f)); n == 0 {
		t.Errorf("no deploy ran for a %q role", appconfig.AllNodes)
	}
}
