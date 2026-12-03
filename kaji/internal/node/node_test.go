package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/docker"
	"github.com/bigint/meridian/kaji/internal/deploy"
	"github.com/bigint/meridian/kaji/nodeapi"
)

const toriiImage = "ghcr.io/bigint/meridian-torii:1.0.0"

// fakeSource serves one Desired, answering "not changed" when the node sends
// its revision back.
type fakeSource struct {
	mu        sync.Mutex
	desired   nodeapi.Desired
	err       error
	reportErr error
	rejectKey string // a report naming this key is refused as invalid
	etags     []string
	reports   []nodeapi.UnitReport
	posts     int // reports accepted
}

func (s *fakeSource) set(d nodeapi.Desired) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d.Revision = nodeapi.Revision(d)
	s.desired = d
}

func (s *fakeSource) Desired(_ context.Context, etag string) (nodeapi.Desired, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.etags = append(s.etags, etag)
	if s.err != nil {
		return nodeapi.Desired{}, false, s.err
	}
	if etag != "" && etag == s.desired.Revision {
		return nodeapi.Desired{}, false, nil
	}
	return s.desired, true, nil
}

func (s *fakeSource) Report(_ context.Context, r nodeapi.Report) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.reportErr != nil {
		return s.reportErr
	}
	for _, u := range r.Units {
		if s.rejectKey != "" && u.Key == s.rejectKey {
			return &RejectedError{Status: 400, Message: "A unit's key must be 1 to 100 characters."}
		}
	}
	s.reports = append(s.reports, r.Units...)
	s.posts++
	return nil
}

func (s *fakeSource) takeReports() []nodeapi.UnitReport {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.reports
	s.reports = nil
	return r
}

func statuses(rs []nodeapi.UnitReport) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.Key+":"+r.Status)
	}
	return out
}

func config(app string) string {
	return "app: " + app + `
image: registry.example.com/` + app + `
servers:
  web:
    hosts: [n1]
    port: 3000
    http:
      hosts: [` + app + `.example.com]
env:
  secret: [SECRET_KEY_BASE]
accessories:
  db:
    image: postgres:17
    hosts: [n1]
    env: { secret: [POSTGRES_PASSWORD] }
  cache:
    image: redis:7
    hosts: [n2]
`
}

func unit(app, version string) nodeapi.Unit {
	u := nodeapi.Unit{
		Key:        nodeapi.Key(app, ""),
		Project:    7,
		Host:       "n1",
		ConfigPath: "config/" + app + ".yml",
		Files:      map[string]string{"config/" + app + ".yml": config(app)},
		Version:    version,
		Secrets:    map[string]string{"SECRET_KEY_BASE": "skb", "POSTGRES_PASSWORD": "pg"},
	}
	u.Fingerprint = nodeapi.Fingerprint(u)
	return u
}

func refingerprint(u nodeapi.Unit) nodeapi.Unit {
	u.Fingerprint = nodeapi.Fingerprint(u)
	return u
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time      { return c.t }
func (c *clock) add(d time.Duration) { c.t = c.t.Add(d) }

type rig struct {
	node *Node
	src  *fakeSource
	f    *fakeDocker
	clk  *clock
	out  *bytes.Buffer
}

func newRig(t *testing.T, statePath string) *rig {
	t.Helper()
	if statePath == "" {
		statePath = filepath.Join(t.TempDir(), "state.json")
	}
	r := &rig{src: &fakeSource{}, f: newFake(), clk: &clock{t: time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)}, out: &bytes.Buffer{}}
	r.f.add(docker.Container{Name: "torii", Image: toriiImage, State: "running"})
	r.node = r.newNode(statePath)
	return r
}

func (r *rig) newNode(statePath string) *Node {
	return &Node{
		Source:     r.src,
		Docker:     r.f,
		Hostname:   "n1",
		ToriiImage: toriiImage,
		StatePath:  statePath,
		Now:        r.clk.now,
		Out:        r.out,
		Settle:     time.Millisecond,
	}
}

func (r *rig) start(t *testing.T) {
	t.Helper()
	if err := r.node.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (r *rig) pass(t *testing.T) {
	t.Helper()
	if err := r.node.Pass(context.Background()); err != nil {
		t.Fatalf("pass: %v\nout:\n%s", err, r.out)
	}
}

func readState(t *testing.T, path string) state {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var s state
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	return s
}

func contains(calls []string, call string) bool { return slices.Contains(calls, call) }

func TestPassAppliesNewUnit(t *testing.T) {
	r := newRig(t, "")
	u := unit("shop", "v1")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{u}})
	r.start(t)
	r.pass(t)

	calls := r.f.Calls()
	for _, want := range []string{
		"Create kaji-lock-shop", "Create shop-db",
		"Pull registry.example.com/shop:v1", "Create shop-web-v1", "Start shop-web-v1",
		"Remove kaji-lock-shop",
	} {
		if !contains(calls, want) {
			t.Errorf("missing %q in:\n%s", want, strings.Join(calls, "\n"))
		}
	}
	if contains(calls, "Create shop-cache") {
		t.Error("started an accessory for another host")
	}
	reps := r.src.takeReports()
	if got := statuses(reps); !slices.Equal(got, []string{"shop:applying", "shop:succeeded"}) {
		t.Fatalf("reports = %v", got)
	}
	if reps[1].Version != "v1" || reps[1].Fingerprint != u.Fingerprint || reps[1].Project != 7 || !reps[1].At.Equal(r.clk.t) {
		t.Errorf("report = %+v", reps[1])
	}
	s := readState(t, r.node.StatePath)
	us := s.Units["shop"]
	if us.Fingerprint != u.Fingerprint || us.Status != nodeapi.StatusSucceeded || us.App != "shop" || us.Project != 7 {
		t.Errorf("state = %+v", s)
	}
	if s.ETag != r.src.desired.Revision {
		t.Errorf("etag = %q, want %q", s.ETag, r.src.desired.Revision)
	}
	b, _ := os.ReadFile(r.node.StatePath)
	if strings.Contains(string(b), "skb") || strings.Contains(string(b), "pg\"") {
		t.Errorf("state holds a secret: %s", b)
	}
}

func TestPassSkipsUnchangedFingerprint(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	r.pass(t)
	if got := r.f.Calls(); len(got) != 0 {
		t.Errorf("docker calls on 304:\n%s", strings.Join(got, "\n"))
	}
	if got := r.src.takeReports(); len(got) != 0 {
		t.Errorf("reports on 304: %v", statuses(got))
	}
	if r.src.etags[1] != r.src.desired.Revision {
		t.Errorf("second fetch sent etag %q", r.src.etags[1])
	}
}

func TestPassFetchErrorChangesNothing(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.start(t)
	r.pass(t)
	before, err := os.ReadFile(r.node.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	r.f.reset()
	r.src.takeReports()

	// Meridian would now list shop for removal, but the fetch fails.
	r.src.set(nodeapi.Desired{Remove: []string{"shop"}})
	r.src.err = errors.New("meridian down")
	r.clk.add(time.Hour)
	err = r.node.Pass(context.Background())
	if err == nil || !strings.Contains(err.Error(), "meridian down") {
		t.Fatalf("err = %v", err)
	}
	if got := r.f.Calls(); len(got) != 0 {
		t.Errorf("docker calls:\n%s", strings.Join(got, "\n"))
	}
	if got := r.src.takeReports(); len(got) != 0 {
		t.Errorf("reports: %v", statuses(got))
	}
	after, err := os.ReadFile(r.node.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("state changed:\n%s\n---\n%s", before, after)
	}
}

func TestPassEmptyVersionOnlyAccessories(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "")}})
	r.start(t)
	r.pass(t)
	calls := r.f.Calls()
	if !contains(calls, "Create shop-db") || !contains(calls, "Pull postgres:17") {
		t.Errorf("accessory not started:\n%s", strings.Join(calls, "\n"))
	}
	for _, c := range calls {
		if strings.HasPrefix(c, "Pull registry.example.com/shop") || strings.HasPrefix(c, "Create shop-web") || c == "Create shop-cache" {
			t.Errorf("unexpected %q", c)
		}
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"shop:applying", "shop:succeeded"}) {
		t.Fatalf("reports = %v", got)
	}
}

func TestPassFailureReportsAndRetries(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.f.fail["Pull registry.example.com/shop:v1"] = errors.New("registry said no")
	r.start(t)
	r.pass(t)

	reps := r.src.takeReports()
	if got := statuses(reps); !slices.Equal(got, []string{"shop:applying", "shop:failed"}) {
		t.Fatalf("reports = %v", got)
	}
	if !strings.Contains(reps[1].Error, "registry said no") {
		t.Errorf("error = %q", reps[1].Error)
	}
	s := readState(t, r.node.StatePath)
	if s.Units["shop"].Status != nodeapi.StatusFailed || !s.Units["shop"].FailedAt.Equal(r.clk.t) {
		t.Errorf("state = %+v", s.Units["shop"])
	}
	if s.ETag != r.src.desired.Revision {
		t.Errorf("etag not saved after a failed unit")
	}

	r.f.reset()
	r.clk.add(30 * time.Second)
	r.pass(t)
	if got := r.f.Calls(); len(got) != 0 {
		t.Errorf("retried before RetryAfter:\n%s", strings.Join(got, "\n"))
	}

	delete(r.f.fail, "Pull registry.example.com/shop:v1")
	r.clk.add(31 * time.Second)
	r.pass(t)
	if !contains(r.f.Calls(), "Create shop-web-v1") {
		t.Errorf("not retried after RetryAfter:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"shop:applying", "shop:succeeded"}) {
		t.Fatalf("retry reports = %v", got)
	}
}

func TestPassErrorTruncatedTo4KiB(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.f.fail["Pull registry.example.com/shop:v1"] = errors.New(strings.Repeat("é", 5000))
	r.start(t)
	r.pass(t)
	reps := r.src.takeReports()
	e := reps[len(reps)-1].Error
	if len(e) == 0 || len(e) > nodeapi.MaxErrorBytes {
		t.Fatalf("error is %d bytes", len(e))
	}
	if !strings.HasSuffix(e, "é") {
		t.Errorf("error cut inside a rune: %q", e[len(e)-4:])
	}
}

func TestPassSecretRotationRedeploys(t *testing.T) {
	r := newRig(t, "")
	u := unit("shop", "v1")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{u}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	u.Secrets = map[string]string{"SECRET_KEY_BASE": "rotated", "POSTGRES_PASSWORD": "pg"}
	u = refingerprint(u)
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{u}})
	r.pass(t)
	if !contains(r.f.Calls(), "Create shop-web-v1") {
		t.Errorf("no new container after a secret change:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"shop:applying", "shop:succeeded"}) {
		t.Fatalf("reports = %v", got)
	}
	if got := readState(t, r.node.StatePath).Units["shop"].Fingerprint; got != u.Fingerprint {
		t.Errorf("fingerprint = %q", got)
	}
}

func TestPassRemovesOnlyListedKnownKeys(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	r.src.set(nodeapi.Desired{Remove: []string{"shop", "ghost"}})
	r.pass(t)
	calls := r.f.Calls()
	if !contains(calls, "Remove shop-web-v1") {
		t.Errorf("shop not removed:\n%s", strings.Join(calls, "\n"))
	}
	if contains(calls, "Remove shop-db") || contains(calls, "Stop shop-db") {
		t.Error("an accessory was removed")
	}
	for _, c := range calls {
		if strings.Contains(c, "ghost") {
			t.Errorf("touched ghost: %q", c)
		}
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"shop:removed"}) {
		t.Fatalf("reports = %v", got)
	}
	if _, ok := readState(t, r.node.StatePath).Units["shop"]; ok {
		t.Error("shop not forgotten")
	}
}

func TestPassNeverRemovesUnlisted(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	r.src.set(nodeapi.Desired{})
	r.pass(t)
	if got := r.f.Calls(); len(got) != 0 {
		t.Errorf("docker calls:\n%s", strings.Join(got, "\n"))
	}
	if got := r.src.takeReports(); len(got) != 0 {
		t.Errorf("reports: %v", statuses(got))
	}
	if _, ok := readState(t, r.node.StatePath).Units["shop"]; !ok {
		t.Error("state forgot an unlisted unit")
	}
}

func TestStartReleasesOwnLocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	old := state{ETag: "old", Units: map[string]unitState{
		"shop": {Project: 7, App: "shop", Fingerprint: "x", Status: nodeapi.StatusSucceeded},
		"blog": {Project: 8, App: "blog", Fingerprint: "y", Status: nodeapi.StatusSucceeded},
	}}
	b, _ := json.Marshal(old)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, path)
	r.f.add(docker.Container{Name: deploy.LockName("shop", ""), State: "created",
		Labels: map[string]string{"meridian.lock.holder": "kaji-node@n1"}})
	r.f.add(docker.Container{Name: deploy.LockName("blog", ""), State: "created",
		Labels: map[string]string{"meridian.lock.holder": "ci@x"}})
	r.start(t)
	if r.f.has(deploy.LockName("shop", "")) {
		t.Error("own lock kept")
	}
	if !r.f.has(deploy.LockName("blog", "")) {
		t.Fatal("someone else's lock released")
	}

	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("blog", "v1")}})
	r.pass(t)
	reps := r.src.takeReports()
	if got := statuses(reps); !slices.Equal(got, []string{"blog:applying", "blog:failed"}) {
		t.Fatalf("reports = %v", got)
	}
	if !strings.Contains(reps[1].Error, "ci@x") {
		t.Errorf("error = %q", reps[1].Error)
	}
}

func TestStateSurvivesRestart(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	r.node = r.newNode(r.node.StatePath)
	r.start(t)
	r.pass(t)
	if last := r.src.etags[len(r.src.etags)-1]; last != r.src.desired.Revision {
		t.Errorf("restarted node sent etag %q, want %q", last, r.src.desired.Revision)
	}
	for _, c := range r.f.Calls() {
		if strings.HasPrefix(c, "Pull") || strings.HasPrefix(c, "Create") {
			t.Errorf("redeployed after restart: %q", c)
		}
	}
}

func TestRestartRetriesFailedUnitOnNextFetch(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.f.fail["Pull registry.example.com/shop:v1"] = errors.New("registry said no")
	r.start(t)
	r.pass(t)
	delete(r.f.fail, "Pull registry.example.com/shop:v1")
	r.f.reset()

	r.node = r.newNode(r.node.StatePath)
	r.start(t)
	r.clk.add(time.Minute)
	r.pass(t)
	if !contains(r.f.Calls(), "Create shop-web-v1") {
		t.Errorf("failed unit not retried after restart:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
}

func TestReportFailureDoesNotBlock(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.src.reportErr = errors.New("reports down")
	r.start(t)
	r.pass(t)
	if !contains(r.f.Calls(), "Create shop-web-v1") {
		t.Error("not applied")
	}
	if readState(t, r.node.StatePath).Units["shop"].Status != nodeapi.StatusSucceeded {
		t.Error("not recorded")
	}
	if !strings.Contains(r.out.String(), "reports down") {
		t.Errorf("report error not logged:\n%s", r.out)
	}
}

func TestRunStopsWhenContextEnds(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.node.Run(ctx, time.Millisecond) }()
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop")
	}
}

func TestStartReleasesOwnLockForUnknownKey(t *testing.T) {
	r := newRig(t, "")
	// A first deploy of "fresh" crashed while holding the lock: the unit
	// never reached state.json.
	r.f.add(docker.Container{Name: deploy.LockName("fresh", "staging"), State: "created",
		Labels: map[string]string{deploy.LockHolderLabel: "kaji-node@n1"}})
	r.f.add(docker.Container{Name: deploy.LockName("blog", ""), State: "created",
		Labels: map[string]string{deploy.LockHolderLabel: "ci@x"}})
	r.start(t)
	if r.f.has(deploy.LockName("fresh", "staging")) {
		t.Error("own lock for a key not in state kept")
	}
	if !r.f.has(deploy.LockName("blog", "")) {
		t.Error("someone else's lock released")
	}
}

func TestFailedRemovalRetriedAfterRestart(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.start(t)
	r.pass(t)

	r.src.set(nodeapi.Desired{Remove: []string{"shop"}})
	r.f.fail["Stop shop-web-v1"] = errors.New("docker hiccup")
	r.pass(t)
	if got := statuses(r.src.takeReports()); !slices.Equal(got[len(got)-1:], []string{"shop:failed"}) {
		t.Fatalf("reports = %v", got)
	}
	us := readState(t, r.node.StatePath).Units["shop"]
	if us.Status != nodeapi.StatusFailed || !us.FailedAt.Equal(r.clk.t) {
		t.Fatalf("state after failed removal = %+v", us)
	}
	delete(r.f.fail, "Stop shop-web-v1")

	// Restart: the stored ETag would get a 304 and hide the removal.
	r.node = r.newNode(r.node.StatePath)
	r.start(t)
	r.f.reset()
	r.clk.add(30 * time.Second)
	r.pass(t)
	if last := r.src.etags[len(r.src.etags)-1]; last != "" {
		t.Errorf("first fetch after restart sent etag %q, want empty", last)
	}
	if contains(r.f.Calls(), "Remove shop-web-v1") {
		t.Error("removal retried before RetryAfter")
	}

	r.clk.add(31 * time.Second)
	r.pass(t)
	if !contains(r.f.Calls(), "Remove shop-web-v1") {
		t.Errorf("removal not retried:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"shop:removed"}) {
		t.Fatalf("reports = %v", got)
	}
	if _, ok := readState(t, r.node.StatePath).Units["shop"]; ok {
		t.Error("shop not forgotten")
	}
}

func TestDroppedReportIsResentNextPass(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.src.reportErr = errors.New("reports down")
	r.start(t)
	r.pass(t)
	if us := readState(t, r.node.StatePath).Unsent["shop"]; us.Status != nodeapi.StatusSucceeded || us.Version != "v1" {
		t.Fatalf("unsent = %+v, want shop succeeded at v1", us)
	}

	r.src.reportErr = nil
	r.f.reset()
	r.pass(t)
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"shop:succeeded"}) {
		t.Fatalf("reports = %v, want the dropped success sent again", got)
	}
	if len(r.f.Calls()) != 0 {
		t.Errorf("resending applied again:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
	if u := readState(t, r.node.StatePath).Unsent; len(u) != 0 {
		t.Errorf("unsent after an accepted report = %+v", u)
	}
	r.pass(t)
	if got := r.src.takeReports(); len(got) != 0 {
		t.Errorf("sent again after it was accepted: %v", statuses(got))
	}
}

func TestUnsentReportSurvivesRestart(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("shop", "v1")}, Remove: []string{}})
	r.src.reportErr = errors.New("reports down")
	r.start(t)
	r.pass(t)

	r.node = r.newNode(r.node.StatePath)
	r.start(t)
	r.src.reportErr = nil
	r.pass(t)
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"shop:succeeded"}) {
		t.Fatalf("reports = %v", got)
	}
}

func TestReportsOfAPassShareAPost(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("blog", "v1"), unit("shop", "v1")}})
	r.start(t)
	r.pass(t)
	got := statuses(r.src.takeReports())
	if want := []string{"blog:applying", "blog:succeeded", "shop:applying", "shop:succeeded"}; !slices.Equal(got, want) {
		t.Fatalf("reports = %v, want %v", got, want)
	}
	// blog's success goes with shop's start.
	if r.src.posts != 3 {
		t.Errorf("%d posts, want 3", r.src.posts)
	}
}

func TestReportsWaitOutRetryAfter(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("blog", "v1"), unit("shop", "v1")}})
	r.src.reportErr = &RetryAfterError{After: time.Minute}
	r.start(t)
	r.pass(t)
	r.src.mu.Lock()
	r.src.reportErr = nil
	r.src.mu.Unlock()

	r.clk.add(30 * time.Second)
	r.pass(t)
	if got := r.src.takeReports(); len(got) != 0 {
		t.Fatalf("reported before Retry-After: %v", statuses(got))
	}
	r.clk.add(31 * time.Second)
	r.pass(t)
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"blog:succeeded", "shop:succeeded"}) {
		t.Fatalf("reports = %v, want both, in one post", got)
	}
	if r.src.posts != 1 {
		t.Errorf("%d posts, want 1", r.src.posts)
	}
}

func TestRejectedReportDoesNotBlockOthers(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit("blog", "v1"), unit("cart", "v1"), unit("shop", "v1")}})
	r.src.rejectKey = "cart"
	r.start(t)
	r.pass(t)
	got := statuses(r.src.takeReports())
	if want := []string{"blog:applying", "blog:succeeded", "shop:applying", "shop:succeeded"}; !slices.Equal(got, want) {
		t.Fatalf("reports = %v, want %v: cart's refused report must not hold back the others", got, want)
	}
	if u := readState(t, r.node.StatePath).Unsent; len(u) != 0 {
		t.Errorf("unsent = %+v, want a refused report dropped, not kept", u)
	}
	r.pass(t)
	if got := r.src.takeReports(); len(got) != 0 {
		t.Errorf("a refused report was sent again: %v", statuses(got))
	}
}

// connectorUnit is a unit that runs only the cloudflared tunnel connector,
// on every node, sent to a node.
func connectorUnit() nodeapi.Unit {
	u := nodeapi.Unit{
		Key:        "edge",
		Project:    7,
		Host:       "n1",
		ConfigPath: "config/edge.yml",
		Files: map[string]string{"config/edge.yml": `app: edge
accessories:
  cloudflared:
    image: cloudflare/cloudflared:2026.11.0
    hosts: ["*"]
    cmd: [tunnel, run]
    env: { secret: [TUNNEL_TOKEN] }
`},
		Secrets:   map[string]string{"TUNNEL_TOKEN": "tok"},
		Connector: true,
		Node:      true,
	}
	u.Fingerprint = nodeapi.Fingerprint(u)
	return u
}

func indexOf(calls []string, call string) int { return slices.Index(calls, call) }

func TestPassAppliesConnectorLast(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{connectorUnit(), unit("web", "v1")}})
	r.start(t)
	r.pass(t)
	calls := r.f.Calls()
	web, edge := indexOf(calls, "Start web-web-v1"), indexOf(calls, "Create edge-cloudflared")
	if web < 0 || edge < 0 || edge < web {
		t.Fatalf("want web started before the connector:\n%s", strings.Join(calls, "\n"))
	}
	// web's success shares a post with edge's start, so sort before comparing.
	got := statuses(r.src.takeReports())
	slices.Sort(got)
	if want := []string{"edge:applying", "edge:succeeded", "web:applying", "web:succeeded"}; !slices.Equal(got, want) {
		t.Fatalf("reports = %v, want %v", got, want)
	}
	us := readState(t, r.node.StatePath).Units["edge"]
	if !us.Connector || !slices.Equal(us.Accessories, []string{"cloudflared"}) {
		t.Errorf("state = %+v, want the connector and its accessory remembered", us)
	}
}

func TestPassHoldsConnectorWhileAppFails(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{connectorUnit(), unit("web", "v1")}})
	r.f.fail["Pull registry.example.com/web:v1"] = errors.New("registry said no")
	r.start(t)
	r.pass(t)
	if calls := r.f.Calls(); contains(calls, "Create edge-cloudflared") {
		t.Fatalf("connector started while web failed:\n%s", strings.Join(calls, "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"web:applying", "web:failed"}) {
		t.Fatalf("reports = %v", got)
	}

	// Still failed, retry not due: still held.
	r.f.reset()
	r.clk.add(30 * time.Second)
	r.pass(t)
	if contains(r.f.Calls(), "Create edge-cloudflared") {
		t.Fatal("connector started while web still failed")
	}

	delete(r.f.fail, "Pull registry.example.com/web:v1")
	r.f.reset()
	r.clk.add(31 * time.Second)
	r.pass(t)
	calls := r.f.Calls()
	web, edge := indexOf(calls, "Start web-web-v1"), indexOf(calls, "Create edge-cloudflared")
	if web < 0 || edge < 0 || edge < web {
		t.Fatalf("want web then the connector once web succeeds:\n%s", strings.Join(calls, "\n"))
	}
}

func TestPassRemovesConnectorFirst(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{connectorUnit(), unit("web", "v1")}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	r.src.set(nodeapi.Desired{Remove: []string{"edge", "web"}})
	r.pass(t)
	calls := r.f.Calls()
	stop, rm, web := indexOf(calls, "Stop edge-cloudflared"), indexOf(calls, "Remove edge-cloudflared"), indexOf(calls, "Stop web-web-v1")
	if stop < 0 || rm < 0 || web < 0 || stop > web || rm > web {
		t.Fatalf("want the connector stopped and removed before web:\n%s", strings.Join(calls, "\n"))
	}
	if contains(calls, "Stop web-db") || contains(calls, "Remove web-db") {
		t.Error("a non-connector accessory was removed")
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"edge:removed", "web:removed"}) {
		t.Fatalf("reports = %v", got)
	}
}

func TestOldStateWithoutConnectorLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	old := `{"etag":"e","units":{"shop":{"project":7,"app":"shop","destination":"","fingerprint":"x","status":"succeeded"}}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := loadState(path)
	if err != nil {
		t.Fatal(err)
	}
	if us := st.Units["shop"]; us.Connector || len(us.Accessories) != 0 || us.App != "shop" {
		t.Errorf("state = %+v", us)
	}
}

func TestFailedConnectorRemovalKeepsApps(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{connectorUnit(), unit("web", "v1")}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	r.src.set(nodeapi.Desired{Remove: []string{"edge", "web"}})
	r.f.fail["Stop edge-cloudflared"] = errors.New("docker hiccup")
	r.pass(t)
	if calls := r.f.Calls(); contains(calls, "Stop web-web-v1") || contains(calls, "Remove web-web-v1") {
		t.Fatalf("web removed while the connector is still up:\n%s", strings.Join(calls, "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"edge:failed"}) {
		t.Fatalf("reports = %v", got)
	}

	// Connector retry not due yet: web still waits.
	delete(r.f.fail, "Stop edge-cloudflared")
	r.f.reset()
	r.clk.add(30 * time.Second)
	r.pass(t)
	if calls := r.f.Calls(); contains(calls, "Stop web-web-v1") {
		t.Fatalf("web removed while the connector's removal waits for a retry:\n%s", strings.Join(calls, "\n"))
	}

	r.f.reset()
	r.clk.add(31 * time.Second)
	r.pass(t)
	calls := r.f.Calls()
	edge, web := indexOf(calls, "Remove edge-cloudflared"), indexOf(calls, "Stop web-web-v1")
	if edge < 0 || web < 0 || edge > web {
		t.Fatalf("want the connector removed, then web:\n%s", strings.Join(calls, "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"edge:removed", "web:removed"}) {
		t.Fatalf("reports = %v", got)
	}
	if units := readState(t, r.node.StatePath).Units; len(units) != 0 {
		t.Errorf("state still holds %v", units)
	}
}

// starUnit is an app whose web role runs on every node, with a db accessory
// named for n1 and a cloudflared connector on every node.
func starUnit(node bool) nodeapi.Unit {
	u := nodeapi.Unit{
		Key:        "edge",
		Project:    7,
		Host:       "n1",
		ConfigPath: "config/edge.yml",
		Files: map[string]string{"config/edge.yml": `app: edge
image: registry.example.com/edge
servers:
  web:
    hosts: ["*"]
    port: 3000
accessories:
  db:
    image: postgres:17
    hosts: [n1]
  cloudflared:
    image: cloudflare/cloudflared:2026.11.0
    hosts: ["*"]
`},
		Version: "v1",
		Secrets: map[string]string{},
		Node:    node,
	}
	u.Fingerprint = nodeapi.Fingerprint(u)
	return u
}

func TestStarRunsOnlyOnANode(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{starUnit(false)}})
	r.start(t)
	r.pass(t)
	calls := r.f.Calls()
	if !contains(calls, "Create edge-db") {
		t.Errorf("db, named for n1, did not start:\n%s", strings.Join(calls, "\n"))
	}
	if contains(calls, "Start edge-web-v1") || contains(calls, "Create edge-cloudflared") {
		t.Fatalf("a \"*\" role or connector ran on a server that is no node:\n%s", strings.Join(calls, "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"edge:applying", "edge:succeeded"}) {
		t.Fatalf("reports = %v", got)
	}

	r.f.reset()
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{starUnit(true)}})
	r.pass(t)
	calls = r.f.Calls()
	if !contains(calls, "Start edge-web-v1") || !contains(calls, "Create edge-cloudflared") {
		t.Fatalf("a node did not run the \"*\" role and connector:\n%s", strings.Join(calls, "\n"))
	}
}

// renamedConnector is connectorUnit with its accessory renamed, as moving to
// Meridian's proposed config renames cloudflared-<label> to cloudflared.
func renamedConnector(from, to string) nodeapi.Unit {
	u := connectorUnit()
	u.Files = map[string]string{"config/edge.yml": strings.Replace(u.Files["config/edge.yml"], "  "+from+":", "  "+to+":", 1)}
	u.Fingerprint = nodeapi.Fingerprint(u)
	return u
}

func TestRenamedConnectorTakesTheOldOneDown(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{renamedConnector("cloudflared", "cloudflared-prod"), unit("web", "v1")}})
	r.start(t)
	r.pass(t)
	if !r.f.has("edge-cloudflared-prod") {
		t.Fatalf("old connector not started:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
	r.f.reset()
	r.src.takeReports()

	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{connectorUnit(), unit("web", "v1")}})
	r.pass(t)
	calls := r.f.Calls()
	create, stop := indexOf(calls, "Create edge-cloudflared"), indexOf(calls, "Stop edge-cloudflared-prod")
	if create < 0 || stop < 0 || stop < create || !contains(calls, "Remove edge-cloudflared-prod") {
		t.Fatalf("want the new connector up, then the old one stopped and removed:\n%s", strings.Join(calls, "\n"))
	}
	if r.f.has("edge-cloudflared-prod") || !r.f.has("edge-cloudflared") {
		t.Fatal("want only the new connector left")
	}
	us := readState(t, r.node.StatePath).Units["edge"]
	if us.Status != nodeapi.StatusSucceeded || !slices.Equal(us.Accessories, []string{"cloudflared"}) {
		t.Errorf("state = %+v", us)
	}
}

func TestRenamedConnectorFailedTakedownIsRetried(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{renamedConnector("cloudflared", "cloudflared-prod"), unit("web", "v1")}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{connectorUnit(), unit("web", "v1")}})
	r.f.fail["Stop edge-cloudflared-prod"] = errors.New("docker hiccup")
	r.pass(t)
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"edge:applying", "edge:failed"}) {
		t.Fatalf("reports = %v", got)
	}
	us := readState(t, r.node.StatePath).Units["edge"]
	if !slices.Equal(us.Accessories, []string{"cloudflared", "cloudflared-prod"}) {
		t.Fatalf("state = %+v, want the old connector remembered", us)
	}

	delete(r.f.fail, "Stop edge-cloudflared-prod")
	r.f.reset()
	r.clk.add(61 * time.Second)
	r.pass(t)
	if r.f.has("edge-cloudflared-prod") {
		t.Fatalf("old connector still up after the retry:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
	if us := readState(t, r.node.StatePath).Units["edge"]; us.Status != nodeapi.StatusSucceeded || !slices.Equal(us.Accessories, []string{"cloudflared"}) {
		t.Errorf("state = %+v", us)
	}
}

// The mesh comes up before any unit, and only when it changed; a mesh that
// fails to apply leaves the units alone.
func TestPassAppliesMeshFirst(t *testing.T) {
	r := newRig(t, "")
	var meshErr error
	applied := 0
	r.node.Mesh = func(_ context.Context, m nodeapi.Mesh) error {
		applied++
		r.f.mu.Lock()
		defer r.f.mu.Unlock()
		if err := r.f.record("Mesh", m.Address); err != nil {
			return err
		}
		return meshErr
	}
	mesh := nodeapi.Mesh{Address: "10.210.0.5/16", Subnet: "10.211.3.0/24", ListenPort: 51820}
	r.src.set(nodeapi.Desired{Mesh: mesh, Units: []nodeapi.Unit{unit("shop", "v1")}})
	r.start(t)
	r.f.reset()

	meshErr = errors.New("no wireguard")
	if err := r.node.Pass(context.Background()); err == nil {
		t.Fatal("a failed mesh didn't fail the pass")
	}
	if calls := r.f.Calls(); !slices.Equal(calls, []string{"Mesh 10.210.0.5/16"}) {
		t.Fatalf("after a failed mesh: %v", calls)
	}

	meshErr = nil
	r.f.reset()
	r.pass(t)
	calls := r.f.Calls()
	if len(calls) < 3 || calls[0] != "Mesh 10.210.0.5/16" || calls[1] != "EnsureNetwork meridian 10.211.3.0/24" {
		t.Fatalf("calls = %v", calls)
	}
	if !contains(calls, "Start shop-web-v1") {
		t.Fatalf("the unit didn't run after the mesh: %v", calls)
	}

	r.pass(t)
	if applied != 2 {
		t.Fatalf("the unchanged mesh was applied %d times, want 2", applied)
	}
}

func TestRevisionCoversTheMesh(t *testing.T) {
	a := nodeapi.Desired{Mesh: nodeapi.Mesh{Address: "10.210.0.5/16"}}
	b := nodeapi.Desired{Mesh: nodeapi.Mesh{Address: "10.210.0.6/16"}}
	if nodeapi.Revision(a) == nodeapi.Revision(b) {
		t.Fatal("a new mesh address left the revision as it was")
	}
}
