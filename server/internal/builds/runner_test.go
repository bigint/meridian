package builds

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/bigint/meridian/kaji/docker"
	"github.com/bigint/meridian/kaji/remote"
	"github.com/bigint/meridian/server/internal/actions"
	"github.com/bigint/meridian/server/internal/store/db"
)

const registryPassword = "s3cret-registry-pass"

// fakeDocker is a Docker Engine answering /build and /images/*/push.
type fakeDocker struct {
	t  *testing.T
	ts *httptest.Server

	mu       sync.Mutex
	built    []string           // tags
	contexts map[string][]entry // tag: the build context's entries
	pushed   []string           // refs
	auths    []map[string]string
	// buildLines and pushLines are the progress lines answered, as JSON
	// objects; nil answers a default line.
	buildLines, pushLines []map[string]any
	// buildStarted, when set, is closed as a build starts, and the build
	// waits for its request to end.
	buildStarted chan struct{}
}

func newFakeDocker(t *testing.T) *fakeDocker {
	d := &fakeDocker{t: t, contexts: map[string][]entry{}}
	d.ts = httptest.NewServer(http.HandlerFunc(d.serve))
	t.Cleanup(d.ts.Close)
	return d
}

func (d *fakeDocker) client() *docker.Client {
	addr := d.ts.Listener.Addr().String()
	return docker.New(func(ctx context.Context) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	})
}

func (d *fakeDocker) serve(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/_ping" {
		w.Header().Set("Api-Version", "1.47")
		io.WriteString(w, "OK")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1.47")
	enc := json.NewEncoder(w)
	switch {
	case path == "/_ping":
		io.WriteString(w, "OK")
	case r.Method == http.MethodPost && path == "/build":
		tag := r.URL.Query().Get("t")
		entries := readTar(d.t, r.Body)
		d.mu.Lock()
		d.built = append(d.built, tag)
		d.contexts[tag] = entries
		lines, started := d.buildLines, d.buildStarted
		d.mu.Unlock()
		if started != nil {
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush()
			close(started)
			<-r.Context().Done()
			return
		}
		if lines == nil {
			lines = []map[string]any{{"stream": "Step 1/2 : FROM scratch\n"}, {"stream": "Successfully tagged " + tag + "\n"}}
		}
		for _, l := range lines {
			enc.Encode(l)
		}
	case r.Method == http.MethodPost && strings.HasPrefix(path, "/images/") && strings.HasSuffix(path, "/push"):
		ref := strings.TrimSuffix(strings.TrimPrefix(path, "/images/"), "/push") + ":" + r.URL.Query().Get("tag")
		auth := map[string]string{}
		if h := r.Header.Get("X-Registry-Auth"); h != "" {
			raw, _ := base64.URLEncoding.DecodeString(h)
			json.Unmarshal(raw, &auth)
		}
		d.mu.Lock()
		d.pushed = append(d.pushed, ref)
		d.auths = append(d.auths, auth)
		lines := d.pushLines
		d.mu.Unlock()
		if lines == nil {
			lines = []map[string]any{{"status": "The push refers to repository"}, {"status": "Pushed", "id": "abc"}}
		}
		for _, l := range lines {
			enc.Encode(l)
		}
	default:
		http.Error(w, `{"message":"no such endpoint"}`, http.StatusNotFound)
	}
}

// fakeDial stands in for SSH: it hands out the fake Docker, as a server
// presenting hostKey would.
type fakeDial struct {
	docker  *fakeDocker
	hostKey string // an authorized_keys line
	err     error  // the dial fails with it, when set

	mu    sync.Mutex
	calls []dialCall
}

type dialCall struct {
	addr, user string
	port       int
	signer     ssh.Signer
}

func newFakeDial(t *testing.T, d *fakeDocker) *fakeDial {
	return &fakeDial{docker: d, hostKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGJ1aWxkLXNlcnZlci1rZXktbmV3LW5ldy1uZXctbmV3"}
}

func (f *fakeDial) dial(ctx context.Context, addr string, port int, user string, signer ssh.Signer, pin *remote.HostKeyPin) (*docker.Client, func(), error) {
	f.mu.Lock()
	f.calls = append(f.calls, dialCall{addr: addr, user: user, port: port, signer: signer})
	f.mu.Unlock()
	if f.err != nil {
		return nil, nil, f.err
	}
	if pin == nil {
		return nil, nil, errors.New("dialled with no host key pin")
	}
	switch {
	case pin.Key != "":
		if strings.TrimSpace(pin.Key) != f.hostKey {
			return nil, nil, fmt.Errorf("ssh %s@%s:%d: %w", user, addr, port, remote.ErrHostKeyChanged)
		}
	case pin.OnFirst != nil:
		if err := pin.OnFirst(f.hostKey + "\n"); err != nil {
			return nil, nil, err
		}
	}
	c := f.docker.client()
	return c, c.Close, nil
}

type deployCall struct {
	app int64
	tag string
}

type fakeDeployer struct {
	mu    sync.Mutex
	calls []deployCall
}

func (d *fakeDeployer) DeployBuilt(_ context.Context, appID int64, tag string) (actions.Done, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, deployCall{appID, tag})
	return actions.Done{Version: tag, Nodes: true}, nil
}

// runnerFixture is a fixture with a build server, a registry password, a
// fake Docker reached through a fake dial, and a runner using them.
type runnerFixture struct {
	*fixture
	docker  *fakeDocker
	dialer  *fakeDial
	deploys *fakeDeployer
	runner  *Runner
	logs    *bytes.Buffer
	server  int64
	project int64
}

func newRunnerFixture(t *testing.T) *runnerFixture {
	f := &runnerFixture{fixture: newFixture(t), logs: &bytes.Buffer{}, deploys: &fakeDeployer{}}
	f.docker = newFakeDocker(t)
	f.dialer = newFakeDial(t, f.docker)
	f.project = f.fixture.project("shop", "nodes")
	f.write(func(q *db.Queries) (err error) {
		f.server, err = q.CreateServer(f.ctx, db.CreateServerParams{Name: "builder", Hostname: "builder", CreatedAt: f.ts(), UpdatedAt: f.ts()})
		return err
	})
	f.exec(`UPDATE servers SET role = 'build', ssh_address = '10.0.0.9', ssh_user = 'deploy', ssh_port = 2222 WHERE id = ?`, f.server)
	nonce, sealed, err := f.vault.Seal(f.project, "REGISTRY_PASSWORD", registryPassword)
	if err != nil {
		t.Fatal(err)
	}
	f.write(func(q *db.Queries) error {
		return q.UpsertSecretValue(f.ctx, db.UpsertSecretValueParams{
			ProjectID: f.project, Name: "REGISTRY_PASSWORD", Nonce: nonce, Ciphertext: sealed, CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
	})
	f.runner = &Runner{
		Store: f.store, Git: f.git, Vault: f.vault, Deploy: f.deploys, Dial: f.dialer.dial,
		Log: slog.New(slog.NewTextHandler(f.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now: func() time.Time { return f.now },
	}
	return f
}

// queued polls the project after giving repo a head whose tarball holds a
// Dockerfile, and returns the build queued.
func (f *runnerFixture) queued(repo string, head string) db.Build {
	f.t.Helper()
	f.git.heads[repo] = head
	f.git.tarballs[head] = gitHubTarball(f.t, "acme-web-"+shortSHA(head), []entry{
		{name: "Dockerfile", body: "FROM scratch\nCOPY . .\n", flag: tar.TypeReg, mode: 0o644},
		{name: "app.txt", body: "hello\n", flag: tar.TypeReg, mode: 0o644},
	})
	f.poll(f.project)
	for _, b := range f.builds() {
		if b.SourceRepo == repo && b.CommitSha == head {
			return b
		}
	}
	f.t.Fatalf("no build of %s at %s was queued", repo, head)
	return db.Build{}
}

func (f *runnerFixture) step() {
	f.t.Helper()
	if _, err := f.runner.step(f.ctx); err != nil {
		f.t.Fatal(err)
	}
}

func TestRunnerBuildsPushesAndDeploys(t *testing.T) {
	f := newRunnerFixture(t)
	production := f.app(appSpec{project: f.project, service: "web", buildOnPush: true, deployOnPush: true})
	f.app(appSpec{project: f.project, service: "web", destination: "staging", buildOnPush: true}) // Deploy on push off
	other := f.app(appSpec{project: f.project, service: "api", deployOnPush: true})               // another image
	b := f.queued("acme/web-src", sha('b'))

	f.step()

	got := f.build(b.ID)
	if got.Status != "pushed" || got.Error.Valid || !got.StartedAt.Valid || !got.FinishedAt.Valid {
		t.Fatalf("build = %+v, want pushed", got)
	}
	const ref = "registry.example.com/acme/web:bbbbbbb"
	if len(f.docker.built) != 1 || f.docker.built[0] != ref {
		t.Fatalf("built %v, want %s", f.docker.built, ref)
	}
	var names []string
	for _, e := range f.docker.contexts[ref] {
		names = append(names, e.name)
	}
	if strings.Join(names, ",") != "Dockerfile,app.txt" {
		t.Fatalf("build context = %v, want the repository's files at its root", names)
	}
	if len(f.docker.pushed) != 1 || f.docker.pushed[0] != ref {
		t.Fatalf("pushed %v, want %s", f.docker.pushed, ref)
	}
	auth := f.docker.auths[0]
	if auth["username"] != "acme" || auth["password"] != registryPassword || auth["serveraddress"] != "registry.example.com" {
		t.Fatalf("push auth = %v", auth)
	}
	if len(f.dialer.calls) != 1 || f.dialer.calls[0].addr != "10.0.0.9" || f.dialer.calls[0].port != 2222 ||
		f.dialer.calls[0].user != "deploy" || f.dialer.calls[0].signer == nil {
		t.Fatalf("dials = %+v", f.dialer.calls)
	}
	server, err := db.New(f.store.ReadDB()).GetServer(f.ctx, f.server)
	if err != nil {
		t.Fatal(err)
	}
	if server.SshHostKey.String != f.dialer.hostKey {
		t.Fatalf("pinned host key = %q, want the first one seen", server.SshHostKey.String)
	}
	if want := []deployCall{{production, "bbbbbbb"}}; fmt.Sprint(f.deploys.calls) != fmt.Sprint(want) {
		t.Fatalf("deploys = %v, want %v (not %d)", f.deploys.calls, want, other)
	}
	if !strings.Contains(got.Log, "Step 1/2 : FROM scratch") || !strings.Contains(got.Log, "The push refers to repository") {
		t.Fatalf("log = %q, want Docker's build and push lines", got.Log)
	}

	// The next build uses the pinned key.
	f.dialer.calls = nil
	f.queued("acme/web-src", sha('c'))
	f.step()
	if b := f.builds()[1]; b.Status != "pushed" {
		t.Fatalf("second build = %+v, want pushed with the pinned key", b)
	}
}

func TestRunnerWaitsWhileTheBuildServerIsDown(t *testing.T) {
	f := newRunnerFixture(t)
	f.app(appSpec{project: f.project, service: "web", buildOnPush: true, deployOnPush: true})
	f.app(appSpec{project: f.project, service: "api", buildOnPush: true, deployOnPush: true})
	builds := []db.Build{f.queued("acme/web-src", sha('b')), f.queued("acme/api-src", sha('c'))}
	f.dialer.err = errors.New("connect to 10.0.0.9:2222: connection refused\nmore")

	for range 3 { // three tries
		f.runner.drain(f.ctx)
	}

	const want = "Meridian can't reach the build server: connect to 10.0.0.9:2222: connection refused"
	for _, b := range builds {
		if got := f.build(b.ID); got.Status != "queued" || got.StartedAt.Valid || got.Error.String != want {
			t.Fatalf("build = %+v, want queued, saying %q", got, want)
		}
	}
	if len(f.dialer.calls) != 3 {
		t.Fatalf("dialled %d times in three tries, want once each", len(f.dialer.calls))
	}
	if len(f.docker.built)+len(f.docker.pushed)+len(f.deploys.calls) != 0 {
		t.Fatal("something was built, pushed or deployed")
	}

	// The server is back: the next try builds both.
	f.dialer.err = nil
	f.runner.drain(f.ctx)
	for _, b := range builds {
		if got := f.build(b.ID); got.Status != "pushed" || got.Error.Valid {
			t.Fatalf("build = %+v, want pushed once the server is back", got)
		}
	}
}

func TestRunnerFailedBuildEndsTheTry(t *testing.T) {
	f := newRunnerFixture(t)
	f.app(appSpec{project: f.project, service: "web", buildOnPush: true, deployOnPush: true})
	f.app(appSpec{project: f.project, service: "api", buildOnPush: true, deployOnPush: true})
	first := f.queued("acme/web-src", sha('b'))
	second := f.queued("acme/api-src", sha('c'))
	// Docker fails the build, after Meridian reached it.
	f.docker.buildLines = []map[string]any{{"error": "no space left on device", "errorDetail": map[string]any{"message": "no space left on device"}}}

	f.runner.drain(f.ctx)

	if got := f.build(first.ID); got.Status != "failed" || !strings.Contains(got.Error.String, "no space left on device") {
		t.Fatalf("build = %+v, want failed with Docker's reason", got)
	}
	if got := f.build(second.ID); got.Status != "queued" || got.Error.Valid {
		t.Fatalf("other build = %+v, want queued for the next try", got)
	}

	f.docker.buildLines = nil
	f.runner.drain(f.ctx)
	if got := f.build(second.ID); got.Status != "pushed" {
		t.Fatalf("other build = %+v, want pushed on the next try", got)
	}
}

func TestRunnerWaitsForABuildServer(t *testing.T) {
	f := newRunnerFixture(t)
	f.exec(`UPDATE servers SET role = 'node' WHERE id = ?`, f.server)
	f.app(appSpec{project: f.project, service: "web", buildOnPush: true})
	b := f.queued("acme/web-src", sha('b'))

	f.step()

	got := f.build(b.ID)
	if got.Status != "queued" || got.Error.String != "No server builds images. Give one the build role on its page." {
		t.Fatalf("build = %+v, want queued, saying why it waits", got)
	}
	if len(f.dialer.calls) != 0 {
		t.Fatal("dialled with no build server")
	}

	// Given a build server, it builds.
	f.exec(`UPDATE servers SET role = 'build' WHERE id = ?`, f.server)
	f.step()
	if got := f.build(b.ID); got.Status != "pushed" || got.Error.Valid {
		t.Fatalf("build = %+v, want pushed", got)
	}
}

func TestRunnerRefusesChangedHostKey(t *testing.T) {
	f := newRunnerFixture(t)
	const pinned = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIG9sZC1vbGQtb2xkLW9sZC1vbGQtb2xkLW9sZC1vbGQ"
	f.exec(`UPDATE servers SET ssh_host_key = ? WHERE id = ?`, pinned, f.server)
	f.app(appSpec{project: f.project, service: "web", buildOnPush: true, deployOnPush: true})
	f.app(appSpec{project: f.project, service: "api", buildOnPush: true, deployOnPush: true})
	builds := []db.Build{f.queued("acme/web-src", sha('b')), f.queued("acme/api-src", sha('c'))}

	f.runner.drain(f.ctx) // one try

	for _, b := range builds {
		got := f.build(b.ID)
		if got.Status != "queued" || got.StartedAt.Valid || !strings.Contains(got.Error.String, "host key changed") || !strings.Contains(got.Error.String, "page") {
			t.Fatalf("build = %+v, want queued: the host key changed, accept it on the server's page", got)
		}
	}
	if len(f.dialer.calls) != 1 {
		t.Fatalf("dialled %d times in one try, want once", len(f.dialer.calls))
	}
	server, err := db.New(f.store.ReadDB()).GetServer(f.ctx, f.server)
	if err != nil {
		t.Fatal(err)
	}
	if server.SshHostKey.String != pinned {
		t.Fatalf("pinned key = %q, want the old one kept", server.SshHostKey.String)
	}
	if len(f.docker.built)+len(f.docker.pushed)+len(f.deploys.calls) != 0 {
		t.Fatal("something was built, pushed or deployed")
	}

	// The operator accepts the new key: the next try builds both, with no
	// new commit.
	f.exec(`UPDATE servers SET ssh_host_key = NULL WHERE id = ?`, f.server)
	f.runner.drain(f.ctx)
	for _, b := range builds {
		if got := f.build(b.ID); got.Status != "pushed" || got.Error.Valid {
			t.Fatalf("build = %+v, want pushed once the key is accepted", got)
		}
	}
	if server, _ = db.New(f.store.ReadDB()).GetServer(f.ctx, f.server); server.SshHostKey.String != f.dialer.hostKey {
		t.Fatalf("pinned key = %q, want the new one", server.SshHostKey.String)
	}
}

func TestRunnerCancel(t *testing.T) {
	f := newRunnerFixture(t)
	f.app(appSpec{project: f.project, service: "web", buildOnPush: true, deployOnPush: true})
	f.app(appSpec{project: f.project, service: "api", buildOnPush: true})
	running := f.queued("acme/web-src", sha('b'))
	waiting := f.queued("acme/api-src", sha('c'))
	f.docker.buildStarted = make(chan struct{})

	done := make(chan error, 1)
	go func() { _, err := f.runner.step(f.ctx); done <- err }()
	select {
	case <-f.docker.buildStarted:
	case <-time.After(10 * time.Second):
		t.Fatal("the build never started")
	}
	if got := f.build(running.ID); got.Status != "building" {
		t.Fatalf("build = %+v, want building", got)
	}
	if err := f.runner.Cancel(running.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the cancelled build never ended")
	}
	if got := f.build(running.ID); got.Status != "cancelled" || !got.FinishedAt.Valid {
		t.Fatalf("build = %+v, want cancelled", got)
	}
	if len(f.docker.pushed)+len(f.deploys.calls) != 0 {
		t.Fatal("a cancelled build was pushed or deployed")
	}

	// A queued build is cancelled where it waits; a finished one can't be.
	if err := f.runner.Cancel(waiting.ID); err != nil {
		t.Fatal(err)
	}
	if got := f.build(waiting.ID); got.Status != "cancelled" {
		t.Fatalf("queued build = %+v, want cancelled", got)
	}
	if err := f.runner.Cancel(running.ID); !errors.Is(err, ErrNotCancellable) {
		t.Fatalf("cancel a finished build: err = %v, want ErrNotCancellable", err)
	}
}

func TestRunnerLogKeepsTail(t *testing.T) {
	f := newRunnerFixture(t)
	f.app(appSpec{project: f.project, service: "web", buildOnPush: true})
	b := f.queued("acme/web-src", sha('b'))
	var lines []map[string]any
	line := strings.Repeat("x", 1000)
	for i := range 1600 { // about 1.6 MB
		lines = append(lines, map[string]any{"stream": fmt.Sprintf("line %d %s\n", i, line)})
	}
	f.docker.buildLines = lines

	f.step()

	got := f.build(b.ID)
	if got.Status != "pushed" {
		t.Fatalf("build = %+v, want pushed", got)
	}
	if len(got.Log) > MaxBuildLogBytes {
		t.Fatalf("log is %d bytes, want at most %d", len(got.Log), MaxBuildLogBytes)
	}
	if len(got.Log) < MaxBuildLogBytes-2000 {
		t.Fatalf("log is %d bytes, want close to %d", len(got.Log), MaxBuildLogBytes)
	}
	if strings.Contains(got.Log, "line 0 ") || !strings.Contains(got.Log, "line 1599 ") {
		t.Fatal("log doesn't keep the tail")
	}
	if !strings.HasSuffix(got.Log, "\n") || !strings.Contains(got.Log, "The push refers to repository") {
		t.Fatalf("log ends %q, want the push's lines last", got.Log[len(got.Log)-200:])
	}
}

func TestRunnerBuildErrorIsInLog(t *testing.T) {
	f := newRunnerFixture(t)
	f.app(appSpec{project: f.project, service: "web", buildOnPush: true, deployOnPush: true})
	b := f.queued("acme/web-src", sha('b'))
	f.docker.buildLines = []map[string]any{
		{"stream": "Step 1/2 : FROM nothing\n"},
		{"error": "pull access denied for nothing\nmore detail", "errorDetail": map[string]any{"message": "pull access denied for nothing\nmore detail"}},
	}

	f.step()

	got := f.build(b.ID)
	if got.Status != "failed" || !strings.Contains(got.Error.String, "pull access denied for nothing") || strings.Contains(got.Error.String, "more detail") {
		t.Fatalf("build = %+v, want failed with the first line of Docker's error", got)
	}
	if !strings.Contains(got.Log, "pull access denied for nothing") {
		t.Fatalf("log = %q, want Docker's error", got.Log)
	}
	if len(f.docker.pushed)+len(f.deploys.calls) != 0 {
		t.Fatal("a failed build was pushed or deployed")
	}
}

func TestRunnerRequeuesBuildingAtStart(t *testing.T) {
	f := newRunnerFixture(t)
	f.app(appSpec{project: f.project, service: "web", buildOnPush: true})
	b := f.queued("acme/web-src", sha('b'))
	f.exec(`UPDATE builds SET status = 'building', started_at = ? WHERE id = ?`, f.ts(), b.ID)
	f.exec(`UPDATE servers SET role = '' WHERE id = ?`, f.server) // so it stays queued

	ctx, cancel := context.WithCancel(f.ctx)
	done := make(chan struct{})
	go func() { f.runner.Run(ctx); close(done) }()
	deadline := time.Now().Add(10 * time.Second)
	for f.build(b.ID).Error.String == "" {
		if time.Now().After(deadline) {
			t.Fatalf("build = %+v, want it queued again", f.build(b.ID))
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if got := f.build(b.ID); got.Status != "queued" || got.StartedAt.Valid {
		t.Fatalf("build = %+v, want queued again", got)
	}
}

func TestRunnerNeverLogsRegistryPassword(t *testing.T) {
	f := newRunnerFixture(t)
	f.app(appSpec{project: f.project, service: "web", buildOnPush: true, deployOnPush: true})
	b := f.queued("acme/web-src", sha('b'))
	// A registry that quotes the password back.
	f.docker.pushLines = []map[string]any{
		{"status": "login with acme:" + registryPassword},
		{"error": "unauthorized: " + registryPassword + " is wrong", "errorDetail": map[string]any{"message": "unauthorized: " + registryPassword + " is wrong"}},
	}

	f.step()

	got := f.build(b.ID)
	if got.Status != "failed" {
		t.Fatalf("build = %+v, want failed", got)
	}
	if !strings.Contains(got.Error.String, "unauthorized") {
		t.Fatalf("error = %q, want the registry's refusal", got.Error.String)
	}
	for what, text := range map[string]string{"error": got.Error.String, "build log": got.Log, "server log": f.logs.String()} {
		if strings.Contains(text, registryPassword) {
			t.Errorf("the %s holds the registry password: %q", what, text)
		}
	}
	var events int
	if err := f.store.ReadDB().QueryRowContext(f.ctx, `SELECT count(*) FROM events WHERE details LIKE ?`, "%"+registryPassword+"%").Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 0 {
		t.Error("an event holds the registry password")
	}
}

// Builds are a project's: two projects building one image from one source
// each get their own build of a commit, and each deploys its own app. A new
// commit in one supersedes only that project's queued build.
func TestRunnerBuildsArePerProject(t *testing.T) {
	f := newRunnerFixture(t)
	shop := f.app(appSpec{project: f.project, service: "web", buildOnPush: true, deployOnPush: true})
	other := f.fixture.project("shop-eu", "nodes")
	nonce, sealed, err := f.vault.Seal(other, "REGISTRY_PASSWORD", registryPassword)
	if err != nil {
		t.Fatal(err)
	}
	f.write(func(q *db.Queries) error {
		return q.UpsertSecretValue(f.ctx, db.UpsertSecretValueParams{
			ProjectID: other, Name: "REGISTRY_PASSWORD", Nonce: nonce, Ciphertext: sealed, CreatedAt: f.ts(), UpdatedAt: f.ts(),
		})
	})
	eu := f.app(appSpec{project: other, service: "web", buildOnPush: true, deployOnPush: true})

	f.queued("acme/web-src", sha('b'))
	f.poll(other)
	got := f.builds()
	if len(got) != 2 || got[0].ProjectID != f.project || got[1].ProjectID != other || got[0].Image != got[1].Image ||
		got[0].CommitSha != got[1].CommitSha || got[0].Status != "queued" || got[1].Status != "queued" {
		t.Fatalf("builds = %+v, want one queued per project", got)
	}

	// A new commit polled in one project leaves the other's build queued.
	f.git.heads["acme/web-src"] = sha('c')
	f.git.tarballs[sha('c')] = f.git.tarballs[sha('b')]
	f.poll(f.project)
	if b := f.build(got[1].ID); b.Status != "queued" {
		t.Fatalf("the other project's build = %+v, want still queued", b)
	}
	if b := f.build(got[0].ID); b.Status != "cancelled" {
		t.Fatalf("this project's older build = %+v, want superseded", b)
	}

	f.step()
	f.step()
	if b := f.build(got[1].ID); b.Status != "pushed" {
		t.Fatalf("the other project's build = %+v, want pushed", b)
	}
	want := map[deployCall]bool{{shop, "ccccccc"}: true, {eu, "bbbbbbb"}: true}
	if len(f.deploys.calls) != 2 || !want[f.deploys.calls[0]] || !want[f.deploys.calls[1]] {
		t.Fatalf("deploys = %v, want each project's app deployed from its own build", f.deploys.calls)
	}
}
