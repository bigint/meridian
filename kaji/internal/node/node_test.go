package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// unit is service's replica 0 at deployment, routed at a generated domain.
func unit(service, deployment int64) nodeapi.Unit {
	u := nodeapi.Unit{
		Key:        fmt.Sprintf("svc-%d-0", service),
		Service:    service,
		Deployment: deployment,
		Image:      fmt.Sprintf("10.210.0.2:5000/1-%d:d%d", service, deployment),
		Env:        map[string]string{"PORT": "8080", "SECRET": "s3cret-value"},
		Port:       8080,
		Domains:    []string{fmt.Sprintf("svc%d-p-1a2b.203-0-113-7.sslip.io", service)},
		HealthPath: "/up",
		Restart:    nodeapi.Restart{Policy: "on-failure", MaxRetries: 10},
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

func hasPrefix(calls []string, prefix string) bool {
	return slices.ContainsFunc(calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func TestPassAppliesNewUnit(t *testing.T) {
	r := newRig(t, "")
	u := unit(5, 1)
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{u}})
	r.start(t)
	r.pass(t)

	calls := r.f.Calls()
	for _, want := range []string{
		"Create kaji-lock-svc-5",
		"Pull 10.210.0.2:5000/1-5:d1", "Create svc-5-web-d1", "Start svc-5-web-d1",
		"Remove kaji-lock-svc-5",
	} {
		if !contains(calls, want) {
			t.Errorf("missing %q in:\n%s", want, strings.Join(calls, "\n"))
		}
	}
	reps := r.src.takeReports()
	if got := statuses(reps); !slices.Equal(got, []string{"svc-5-0:applying", "svc-5-0:succeeded"}) {
		t.Fatalf("reports = %v", got)
	}
	if reps[1].Deployment != 1 || reps[1].Fingerprint != u.Fingerprint || !reps[1].At.Equal(r.clk.t) {
		t.Errorf("report = %+v", reps[1])
	}
	s := readState(t, r.node.StatePath)
	us := s.Units["svc-5-0"]
	if us.Fingerprint != u.Fingerprint || us.Status != nodeapi.StatusSucceeded || us.App != "svc-5" || us.Deployment != 1 {
		t.Errorf("state = %+v", s)
	}
	if s.ETag != r.src.desired.Revision {
		t.Errorf("etag = %q, want %q", s.ETag, r.src.desired.Revision)
	}
	b, _ := os.ReadFile(r.node.StatePath)
	if strings.Contains(string(b), "s3cret-value") {
		t.Errorf("state holds a variable's value: %s", b)
	}
}

// A structured unit runs as one container with its command, env and restart
// policy, on the meridian network, routed by Torii at its domains.
func TestPassDeploysStructuredUnit(t *testing.T) {
	r := newRig(t, "")
	u := unit(5, 3)
	u.Command = []string{"sh", "-c", "node server.js"}
	u = refingerprint(u)
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{u}})
	r.start(t)
	r.pass(t)

	s, ok := r.f.spec("svc-5-web-d3")
	if !ok {
		t.Fatalf("no container svc-5-web-d3:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
	if s.Image != "10.210.0.2:5000/1-5:d3" || s.Restart != "on-failure:10" || s.Network != "meridian" {
		t.Errorf("spec = %+v", s)
	}
	if !slices.Equal(s.Cmd, []string{"sh", "-c", "node server.js"}) {
		t.Errorf("cmd = %v", s.Cmd)
	}
	if !slices.Contains(s.Env, "PORT=8080") || !slices.Contains(s.Env, "SECRET=s3cret-value") {
		t.Errorf("env = %v", s.Env)
	}
	if s.Labels["service"] != "svc-5" || s.Labels["role"] != "web" {
		t.Errorf("labels = %v", s.Labels)
	}
	var torii string
	for _, c := range r.f.Calls() {
		if strings.HasPrefix(c, "Exec torii torii deploy") {
			torii = c
		}
	}
	for _, want := range []string{"torii deploy svc-5-web ", ":8080", "--host svc5-p-1a2b.203-0-113-7.sslip.io", "--tls", "--health-path /up"} {
		if !strings.Contains(torii, want) {
			t.Errorf("torii deploy lacks %q: %q", want, torii)
		}
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"svc-5-0:applying", "svc-5-0:succeeded"}) {
		t.Fatalf("reports = %v", got)
	}
}

func TestPassSkipsUnchangedFingerprint(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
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
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
	r.start(t)
	r.pass(t)
	before, err := os.ReadFile(r.node.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	r.f.reset()
	r.src.takeReports()

	// Meridian would now list the unit for removal, but the fetch fails.
	r.src.set(nodeapi.Desired{Remove: []string{"svc-5-0"}})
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

func TestPassFailureReportsAndRetries(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
	r.f.fail["Pull 10.210.0.2:5000/1-5:d1"] = errors.New("registry said no")
	r.start(t)
	r.pass(t)

	reps := r.src.takeReports()
	if got := statuses(reps); !slices.Equal(got, []string{"svc-5-0:applying", "svc-5-0:failed"}) {
		t.Fatalf("reports = %v", got)
	}
	if !strings.Contains(reps[1].Error, "registry said no") || reps[1].Deployment != 1 {
		t.Errorf("report = %+v", reps[1])
	}
	s := readState(t, r.node.StatePath)
	if s.Units["svc-5-0"].Status != nodeapi.StatusFailed || !s.Units["svc-5-0"].FailedAt.Equal(r.clk.t) {
		t.Errorf("state = %+v", s.Units["svc-5-0"])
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

	delete(r.f.fail, "Pull 10.210.0.2:5000/1-5:d1")
	r.clk.add(31 * time.Second)
	r.pass(t)
	if !contains(r.f.Calls(), "Create svc-5-web-d1") {
		t.Errorf("not retried after RetryAfter:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"svc-5-0:applying", "svc-5-0:succeeded"}) {
		t.Fatalf("retry reports = %v", got)
	}
}

func TestPassErrorTruncatedTo4KiB(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
	r.f.fail["Pull 10.210.0.2:5000/1-5:d1"] = errors.New(strings.Repeat("é", 5000))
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

func TestPassEnvChangeRedeploys(t *testing.T) {
	r := newRig(t, "")
	u := unit(5, 1)
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{u}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	u.Env = map[string]string{"PORT": "8080", "SECRET": "rotated"}
	u = refingerprint(u)
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{u}})
	r.pass(t)
	if !contains(r.f.Calls(), "Create svc-5-web-d1") {
		t.Errorf("no new container after an env change:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"svc-5-0:applying", "svc-5-0:succeeded"}) {
		t.Fatalf("reports = %v", got)
	}
	if got := readState(t, r.node.StatePath).Units["svc-5-0"].Fingerprint; got != u.Fingerprint {
		t.Errorf("fingerprint = %q", got)
	}
}

func TestPassRemovesOnlyListedKnownKeys(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	r.src.set(nodeapi.Desired{Remove: []string{"svc-5-0", "svc-99-0"}})
	r.pass(t)
	calls := r.f.Calls()
	if !contains(calls, "Remove svc-5-web-d1") || !contains(calls, "Exec torii torii remove svc-5-web") {
		t.Errorf("svc-5 not removed:\n%s", strings.Join(calls, "\n"))
	}
	for _, c := range calls {
		if strings.Contains(c, "svc-99") {
			t.Errorf("touched svc-99: %q", c)
		}
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"svc-5-0:removed"}) {
		t.Fatalf("reports = %v", got)
	}
	if _, ok := readState(t, r.node.StatePath).Units["svc-5-0"]; ok {
		t.Error("svc-5-0 not forgotten")
	}
}

// A unit kaji node remembers under a name Meridian's services never have,
// as from before structured units, is forgotten on removal and its
// containers and Torii route are left alone: on a one-box install that is
// Meridian's own route.
func TestRemoveLeavesForeignToriiRoutes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	old := `{"etag":"e","units":{"meridian":{"app":"meridian","fingerprint":"x","status":"succeeded"}}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, path)
	r.f.add(docker.Container{Name: "meridian-web-v1", State: "running",
		Labels: deploy.Labels("meridian", "web", "", "v1")})
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
	r.start(t)
	r.pass(t)
	r.f.reset()
	r.src.takeReports()

	r.src.set(nodeapi.Desired{Remove: []string{"meridian", "svc-5-0"}})
	r.pass(t)
	calls := r.f.Calls()
	if hasPrefix(calls, "Exec torii torii remove meridian") || contains(calls, "Stop meridian-web-v1") || contains(calls, "Remove meridian-web-v1") {
		t.Fatalf("touched Meridian's own route or container:\n%s", strings.Join(calls, "\n"))
	}
	if !r.f.has("meridian-web-v1") {
		t.Fatal("meridian-web-v1 is gone")
	}
	if !contains(calls, "Exec torii torii remove svc-5-web") {
		t.Errorf("svc-5's route not removed:\n%s", strings.Join(calls, "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"meridian:removed", "svc-5-0:removed"}) {
		t.Fatalf("reports = %v", got)
	}
	if units := readState(t, r.node.StatePath).Units; len(units) != 0 {
		t.Errorf("state still holds %v", units)
	}
}

func TestPassNeverRemovesUnlisted(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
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
	if _, ok := readState(t, r.node.StatePath).Units["svc-5-0"]; !ok {
		t.Error("state forgot an unlisted unit")
	}
}

func TestStartReleasesOwnLocks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	old := state{ETag: "old", Units: map[string]unitState{
		"svc-5-0": {Service: 5, App: "svc-5", Fingerprint: "x", Status: nodeapi.StatusSucceeded},
		"svc-6-0": {Service: 6, App: "svc-6", Fingerprint: "y", Status: nodeapi.StatusSucceeded},
	}}
	b, _ := json.Marshal(old)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	r := newRig(t, path)
	r.f.add(docker.Container{Name: deploy.LockName("svc-5", ""), State: "created",
		Labels: map[string]string{deploy.LockHolderLabel: "kaji-node@n1"}})
	r.f.add(docker.Container{Name: deploy.LockName("svc-6", ""), State: "created",
		Labels: map[string]string{deploy.LockHolderLabel: "someone@x"}})
	r.start(t)
	if r.f.has(deploy.LockName("svc-5", "")) {
		t.Error("own lock kept")
	}
	if !r.f.has(deploy.LockName("svc-6", "")) {
		t.Fatal("someone else's lock released")
	}

	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(6, 1)}})
	r.pass(t)
	reps := r.src.takeReports()
	if got := statuses(reps); !slices.Equal(got, []string{"svc-6-0:applying", "svc-6-0:failed"}) {
		t.Fatalf("reports = %v", got)
	}
	if !strings.Contains(reps[1].Error, "someone@x") {
		t.Errorf("error = %q", reps[1].Error)
	}
}

func TestStateSurvivesRestart(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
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
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
	r.f.fail["Pull 10.210.0.2:5000/1-5:d1"] = errors.New("registry said no")
	r.start(t)
	r.pass(t)
	delete(r.f.fail, "Pull 10.210.0.2:5000/1-5:d1")
	r.f.reset()

	r.node = r.newNode(r.node.StatePath)
	r.start(t)
	r.clk.add(time.Minute)
	r.pass(t)
	if !contains(r.f.Calls(), "Create svc-5-web-d1") {
		t.Errorf("failed unit not retried after restart:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
}

func TestReportFailureDoesNotBlock(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
	r.src.reportErr = errors.New("reports down")
	r.start(t)
	r.pass(t)
	if !contains(r.f.Calls(), "Create svc-5-web-d1") {
		t.Error("not applied")
	}
	if readState(t, r.node.StatePath).Units["svc-5-0"].Status != nodeapi.StatusSucceeded {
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
	// A first deploy of svc-9 crashed while holding the lock: the unit
	// never reached state.json.
	r.f.add(docker.Container{Name: deploy.LockName("svc-9", ""), State: "created",
		Labels: map[string]string{deploy.LockHolderLabel: "kaji-node@n1"}})
	r.f.add(docker.Container{Name: deploy.LockName("svc-6", ""), State: "created",
		Labels: map[string]string{deploy.LockHolderLabel: "someone@x"}})
	r.start(t)
	if r.f.has(deploy.LockName("svc-9", "")) {
		t.Error("own lock for a key not in state kept")
	}
	if !r.f.has(deploy.LockName("svc-6", "")) {
		t.Error("someone else's lock released")
	}
}

func TestFailedRemovalRetriedAfterRestart(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
	r.start(t)
	r.pass(t)

	r.src.set(nodeapi.Desired{Remove: []string{"svc-5-0"}})
	r.f.fail["Stop svc-5-web-d1"] = errors.New("docker hiccup")
	r.pass(t)
	if got := statuses(r.src.takeReports()); !slices.Equal(got[len(got)-1:], []string{"svc-5-0:failed"}) {
		t.Fatalf("reports = %v", got)
	}
	us := readState(t, r.node.StatePath).Units["svc-5-0"]
	if us.Status != nodeapi.StatusFailed || !us.FailedAt.Equal(r.clk.t) {
		t.Fatalf("state after failed removal = %+v", us)
	}
	delete(r.f.fail, "Stop svc-5-web-d1")

	// Restart: the stored ETag would get a 304 and hide the removal.
	r.node = r.newNode(r.node.StatePath)
	r.start(t)
	r.f.reset()
	r.clk.add(30 * time.Second)
	r.pass(t)
	if last := r.src.etags[len(r.src.etags)-1]; last != "" {
		t.Errorf("first fetch after restart sent etag %q, want empty", last)
	}
	if contains(r.f.Calls(), "Remove svc-5-web-d1") {
		t.Error("removal retried before RetryAfter")
	}

	r.clk.add(31 * time.Second)
	r.pass(t)
	if !contains(r.f.Calls(), "Remove svc-5-web-d1") {
		t.Errorf("removal not retried:\n%s", strings.Join(r.f.Calls(), "\n"))
	}
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"svc-5-0:removed"}) {
		t.Fatalf("reports = %v", got)
	}
	if _, ok := readState(t, r.node.StatePath).Units["svc-5-0"]; ok {
		t.Error("svc-5-0 not forgotten")
	}
}

func TestDroppedReportIsResentNextPass(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}})
	r.src.reportErr = errors.New("reports down")
	r.start(t)
	r.pass(t)
	if us := readState(t, r.node.StatePath).Unsent["svc-5-0"]; us.Status != nodeapi.StatusSucceeded || us.Deployment != 1 {
		t.Fatalf("unsent = %+v, want svc-5-0 succeeded at deployment 1", us)
	}

	r.src.reportErr = nil
	r.f.reset()
	r.pass(t)
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"svc-5-0:succeeded"}) {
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
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1)}, Remove: []string{}})
	r.src.reportErr = errors.New("reports down")
	r.start(t)
	r.pass(t)

	r.node = r.newNode(r.node.StatePath)
	r.start(t)
	r.src.reportErr = nil
	r.pass(t)
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"svc-5-0:succeeded"}) {
		t.Fatalf("reports = %v", got)
	}
}

func TestReportsOfAPassShareAPost(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1), unit(6, 1)}})
	r.start(t)
	r.pass(t)
	got := statuses(r.src.takeReports())
	if want := []string{"svc-5-0:applying", "svc-5-0:succeeded", "svc-6-0:applying", "svc-6-0:succeeded"}; !slices.Equal(got, want) {
		t.Fatalf("reports = %v, want %v", got, want)
	}
	// svc-5's success goes with svc-6's start.
	if r.src.posts != 3 {
		t.Errorf("%d posts, want 3", r.src.posts)
	}
}

func TestReportsWaitOutRetryAfter(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1), unit(6, 1)}})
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
	if got := statuses(r.src.takeReports()); !slices.Equal(got, []string{"svc-5-0:succeeded", "svc-6-0:succeeded"}) {
		t.Fatalf("reports = %v, want both, in one post", got)
	}
	if r.src.posts != 1 {
		t.Errorf("%d posts, want 1", r.src.posts)
	}
}

func TestRejectedReportDoesNotBlockOthers(t *testing.T) {
	r := newRig(t, "")
	r.src.set(nodeapi.Desired{Units: []nodeapi.Unit{unit(5, 1), unit(6, 1), unit(7, 1)}})
	r.src.rejectKey = "svc-6-0"
	r.start(t)
	r.pass(t)
	got := statuses(r.src.takeReports())
	if want := []string{"svc-5-0:applying", "svc-5-0:succeeded", "svc-7-0:applying", "svc-7-0:succeeded"}; !slices.Equal(got, want) {
		t.Fatalf("reports = %v, want %v: svc-6's refused report must not hold back the others", got, want)
	}
	if u := readState(t, r.node.StatePath).Unsent; len(u) != 0 {
		t.Errorf("unsent = %+v, want a refused report dropped, not kept", u)
	}
	r.pass(t)
	if got := r.src.takeReports(); len(got) != 0 {
		t.Errorf("a refused report was sent again: %v", statuses(got))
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
	r.src.set(nodeapi.Desired{Mesh: mesh, Units: []nodeapi.Unit{unit(5, 1)}})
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
	if !contains(calls, "Start svc-5-web-d1") {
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
