package builds

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/docker"
	"github.com/bigint/meridian/kaji/remote"
	"github.com/bigint/meridian/server/internal/actions"
	"github.com/bigint/meridian/server/internal/buildkey"
	"github.com/bigint/meridian/server/internal/desired"
	"github.com/bigint/meridian/server/internal/githost"
	"github.com/bigint/meridian/server/internal/store"
	"github.com/bigint/meridian/server/internal/store/db"
	"github.com/bigint/meridian/server/internal/vault"
)

// MaxBuildLogBytes is how much of a build's log is kept: its last 1 MiB.
const MaxBuildLogBytes = 1 << 20

// pollEvery is how often the runner looks for a queued build.
const pollEvery = 5 * time.Second

// flushEvery is how often a running build's log is written, so its page
// shows progress.
const flushEvery = 2 * time.Second

// writeTimeout bounds the writes that record how a build ended, which run
// past the build's own context.
const writeTimeout = 5 * time.Second

// Why a queued build can't start; it stays queued, saying so.
const (
	noBuildServer = "No server builds images. Give one the build role on its page."
	noVault       = "Meridian has no MERIDIAN_SECRETS_KEY, so it has no key to reach the build server."
)

const hostKeyChanged = "The build server's SSH host key changed. Accept the new key on its page to build again."

// ErrNotCancellable is Cancel's error for a build that is neither queued nor
// running.
var ErrNotCancellable = errors.New("builds: the build is neither queued nor running")

// errCancelled is the cause a cancelled build's context ends with.
var errCancelled = errors.New("the build was cancelled")

// errHostKeyChanged is a dial refused for the build server's new host key.
var errHostKeyChanged = shown(hostKeyChanged)

// errBuildEnded stops the tarball's copy once Docker is done reading it.
var errBuildEnded = errors.New("the build ended")

// Deployer asks for a deploy of a pushed tag; *actions.Actions is one.
type Deployer interface {
	DeployBuilt(ctx context.Context, appID int64, tag string) (actions.Done, error)
}

// DialFunc reaches the build server's Docker over SSH, as user with signer,
// checking its host key against pin. close releases the connection.
type DialFunc func(ctx context.Context, addr string, port int, user string, signer ssh.Signer, pin *remote.HostKeyPin) (*docker.Client, func(), error)

// Runner builds queued builds, one at a time, on the one build server.
type Runner struct {
	Store *store.Store
	Git   githost.Host
	Vault *vault.Vault
	// Deploy, when set, deploys each pushed build where Deploy on push is
	// on. Unset, builds are pushed and deploy nowhere.
	Deploy Deployer
	// Dial defaults to DialSSH.
	Dial DialFunc
	Log  *slog.Logger
	Now  func() time.Time

	mu      sync.Mutex
	running *runningBuild
}

type runningBuild struct {
	id     int64
	cancel context.CancelCauseFunc
}

// DialSSH reaches the Docker Engine on addr over SSH.
func DialSSH(ctx context.Context, addr string, port int, user string, signer ssh.Signer, pin *remote.HostKeyPin) (*docker.Client, func(), error) {
	h, err := remote.Dial(ctx, addr, appconfig.SSH{User: user, Port: port}, "", remote.Auth{Signer: signer, Pin: pin}, io.Discard)
	if err != nil {
		return nil, nil, err
	}
	c := docker.New(h.DialDocker)
	return c, func() { c.Close(); h.Close() }, nil
}

func (r *Runner) now() time.Time {
	if r.Now == nil {
		return time.Now().UTC()
	}
	return r.Now().UTC()
}

func (r *Runner) log() *slog.Logger {
	if r.Log == nil {
		return slog.Default()
	}
	return r.Log
}

// Run builds until ctx ends: at once, then every pollEvery, every queued
// build, oldest first. Builds a stopped Meridian left building are queued
// again first.
func (r *Runner) Run(ctx context.Context) {
	err := r.Store.WriteTx(ctx, func(tx *sql.Tx) error { return db.New(tx).RequeueBuilding(ctx) })
	if err != nil && ctx.Err() == nil {
		r.log().Error("queue the builds left building again", "error", err)
	}
	t := time.NewTicker(pollEvery)
	defer t.Stop()
	for {
		r.drain(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// drain is one try: it runs queued builds back to back until none is left,
// none can start, or the build server can't be reached. The rest wait for
// the next try.
func (r *Runner) drain(ctx context.Context) {
	for ctx.Err() == nil {
		more, err := r.step(ctx)
		if err != nil && ctx.Err() == nil {
			r.log().Error("run a build", "error", err)
		}
		if !more || err != nil {
			return
		}
	}
}

// Cancel ends a build: a running one's context, or a queued one where it
// waits. Both end cancelled.
func (r *Runner) Cancel(buildID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.running != nil && r.running.id == buildID {
		r.running.cancel(errCancelled)
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	var n int64
	err := r.Store.WriteTx(ctx, func(tx *sql.Tx) (err error) {
		n, err = db.New(tx).CancelQueuedBuild(ctx, db.CancelQueuedBuildParams{
			FinishedAt: store.NullTime{Time: store.Time{Time: r.now()}, Valid: true}, ID: buildID,
		})
		return err
	})
	if err != nil {
		return fmt.Errorf("builds: cancel build %d: %w", buildID, err)
	}
	if n == 0 {
		return ErrNotCancellable
	}
	return nil
}

// step runs the oldest queued build. It is true when the next one may run
// at once; false when there is none, none can start (every queued build then
// says why), or the build server can't be reached, so the rest wait for the
// next try rather than each failing the same way.
func (r *Runner) step(ctx context.Context) (bool, error) {
	q := db.New(r.Store.ReadDB())
	b, err := q.OldestQueuedBuild(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("builds: find a queued build: %w", err)
	}
	server, err := q.GetBuildServer(ctx)
	waiting := ""
	switch {
	case errors.Is(err, sql.ErrNoRows):
		waiting = noBuildServer
	case err != nil:
		return false, fmt.Errorf("builds: find the build server: %w", err)
	case r.Vault == nil:
		waiting = noVault
	}
	err = r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		return db.New(tx).SetQueuedBuildsWaiting(ctx, sql.NullString{String: waiting, Valid: waiting != ""})
	})
	if err != nil {
		return false, fmt.Errorf("builds: say why builds wait: %w", err)
	}
	if waiting != "" {
		return false, nil
	}

	buildCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	r.mu.Lock()
	var started int64
	err = r.Store.WriteTx(ctx, func(tx *sql.Tx) (err error) {
		started, err = db.New(tx).StartBuild(ctx, db.StartBuildParams{
			StartedAt: store.NullTime{Time: store.Time{Time: r.now()}, Valid: true}, ID: b.ID,
		})
		return err
	})
	if err == nil && started == 1 {
		r.running = &runningBuild{id: b.ID, cancel: cancel}
	}
	r.mu.Unlock()
	if err != nil {
		return false, fmt.Errorf("builds: start build %d: %w", b.ID, err)
	}
	if started == 0 {
		return true, nil // cancelled or superseded since it was read
	}

	log := &buildLog{}
	stopFlush := r.flushLog(buildCtx, b.ID, log)
	err = r.build(buildCtx, b, server, log)
	stopFlush()
	r.mu.Lock()
	r.running = nil
	r.mu.Unlock()

	status, reason := "pushed", ""
	switch {
	case err == nil:
	case errors.Is(context.Cause(buildCtx), errCancelled):
		status = "cancelled"
		fmt.Fprintln(log, "Cancelled.")
	case ctx.Err() != nil:
		return false, nil // Meridian is stopping: the next start queues it again
	case errors.Is(err, errHostKeyChanged):
		// Nothing ran on the server: the build waits, with the others,
		// until the operator accepts the new key.
		fmt.Fprintln(log, hostKeyChanged)
		return false, r.wait(ctx, b.ID, hostKeyChanged, log)
	default:
		status, reason = "failed", firstLine(log.redact(err.Error()))
		fmt.Fprintln(log, "Error: "+reason)
	}
	if err := r.finish(ctx, b.ID, status, reason, log); err != nil {
		return false, err
	}
	if status != "pushed" {
		r.log().Info("build ended", "build", b.ID, "image", b.Image, "tag", b.Tag, "status", status, "error", reason)
		var down unreachable
		return !errors.As(err, &down), nil
	}
	r.log().Info("build pushed", "build", b.ID, "image", b.Image, "tag", b.Tag)
	if r.deploy(ctx, b, log) {
		if err := r.writeLog(ctx, b.ID, log); err != nil {
			return false, err
		}
	}
	return true, nil
}

// wait puts build id back in the queue, and says on every queued build why
// none runs.
func (r *Runner) wait(ctx context.Context, id int64, reason string, log *buildLog) error {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	err := r.Store.WriteTx(wctx, func(tx *sql.Tx) error {
		q := db.New(tx)
		if err := q.RequeueBuild(wctx, db.RequeueBuildParams{Log: log.String(), ID: id}); err != nil {
			return err
		}
		return q.SetQueuedBuildsWaiting(wctx, sql.NullString{String: reason, Valid: true})
	})
	if err != nil {
		return fmt.Errorf("builds: queue build %d again: %w", id, err)
	}
	return nil
}

// finish records how build id ended, past ctx's end for a moment.
func (r *Runner) finish(ctx context.Context, id int64, status, reason string, log *buildLog) error {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	err := r.Store.WriteTx(wctx, func(tx *sql.Tx) error {
		return db.New(tx).FinishBuild(wctx, db.FinishBuildParams{
			Status: status, Error: sql.NullString{String: reason, Valid: reason != ""}, Log: log.String(),
			FinishedAt: store.NullTime{Time: store.Time{Time: r.now()}, Valid: true}, ID: id,
		})
	})
	if err != nil {
		return fmt.Errorf("builds: record that build %d ended %s: %w", id, status, err)
	}
	return nil
}

func (r *Runner) writeLog(ctx context.Context, id int64, log *buildLog) error {
	wctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	err := r.Store.WriteTx(wctx, func(tx *sql.Tx) error {
		return db.New(tx).SetBuildLog(wctx, db.SetBuildLogParams{Log: log.String(), ID: id})
	})
	if err != nil {
		return fmt.Errorf("builds: write the log of build %d: %w", id, err)
	}
	return nil
}

// flushLog writes the log every flushEvery while it changes, until the
// returned func is called.
func (r *Runner) flushLog(ctx context.Context, id int64, log *buildLog) func() {
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(flushEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-t.C:
				if !log.takeDirty() {
					continue
				}
				if err := r.writeLog(ctx, id, log); err != nil && ctx.Err() == nil {
					r.log().Warn("write a build's log", "build", id, "error", err)
				}
			}
		}
	}()
	return func() { close(stop); <-done }
}

// build builds b on server and pushes it. Every step's output goes to log.
func (r *Runner) build(ctx context.Context, b db.Build, server db.Server, log *buildLog) error {
	q := db.New(r.Store.ReadDB())
	project, err := q.GetProject(ctx, b.ProjectID)
	if err != nil {
		return fmt.Errorf("read the project: %w", err)
	}
	apps, err := r.appsOf(ctx, b, false)
	if err != nil {
		return err
	}
	if len(apps) == 0 {
		return fmt.Errorf("no app builds %s from %s any more", b.Image, b.SourceRepo)
	}
	app := apps[0]
	cfg, err := appconfig.Load(maps.Clone(map[string]string(app.ConfigFiles)), app.ConfigPath, app.Destination)
	if err != nil {
		return fmt.Errorf("the config doesn't load: %w", err)
	}
	auth, err := r.registryAuth(ctx, project.ID, cfg.Registry)
	if err != nil {
		return err
	}
	if auth != nil {
		log.hide(auth.Password)
	}

	_, signer, err := buildkey.Get(ctx, r.Store, r.Vault)
	if err != nil {
		return fmt.Errorf("open Meridian's build key: %w", err)
	}
	addr := strings.TrimSpace(server.SshAddress.String)
	if addr == "" {
		return fmt.Errorf("the build server %s has no SSH address; set it on its page", server.Name)
	}
	user, port := server.SshUser.String, int(server.SshPort.Int64)
	if user == "" {
		user = "root"
	}
	if port == 0 {
		port = 22
	}
	pin := &remote.HostKeyPin{Key: server.SshHostKey.String}
	if pin.Key == "" {
		pin.OnFirst = func(key string) error { return r.pinHostKey(ctx, server.ID, key) }
	}
	ref := b.Image + ":" + b.Tag
	fmt.Fprintf(log, "Building %s from %s at %s on %s (%s@%s:%d)\n", ref, b.SourceRepo, b.CommitSha, server.Name, user, addr, port)
	dial := r.Dial
	if dial == nil {
		dial = DialSSH
	}
	client, closeClient, err := dial(ctx, addr, port, user, signer, pin)
	if errors.Is(err, remote.ErrHostKeyChanged) {
		return errHostKeyChanged
	}
	if err != nil {
		return unreachable("Meridian can't reach the build server: " + err.Error())
	}
	defer closeClient()

	tarball, err := r.Git.Tarball(ctx, githost.Repo{FullName: b.SourceRepo, InstallationID: project.InstallationID.Int64}, b.CommitSha)
	if err != nil {
		return fmt.Errorf("download %s at %s: %w", b.SourceRepo, shortSHA(b.CommitSha), err)
	}
	defer tarball.Close()
	pr, pw := io.Pipe()
	stripped := make(chan error, 1)
	go func() {
		err := StripTopDir(tarball, pw)
		pw.CloseWithError(err)
		stripped <- err
	}()
	buildErr := client.Build(ctx, ref, pr, log)
	pr.CloseWithError(errBuildEnded)
	if err := <-stripped; err != nil && !errors.Is(err, errBuildEnded) && ctx.Err() == nil {
		return fmt.Errorf("read the source of %s: %w", b.SourceRepo, err)
	}
	if buildErr != nil {
		return buildErr
	}

	fmt.Fprintf(log, "Pushing %s\n", ref)
	return client.Push(ctx, ref, auth, log)
}

// appsOf is the project's apps built by b, oldest first; with onPush, only
// those with Deploy on push.
func (r *Runner) appsOf(ctx context.Context, b db.Build, onPush bool) ([]db.App, error) {
	all, err := db.New(r.Store.ReadDB()).ListAppsByProject(ctx, b.ProjectID)
	if err != nil {
		return nil, fmt.Errorf("list the project's apps: %w", err)
	}
	var out []db.App
	for _, app := range all {
		if app.SourceRepo.String == b.SourceRepo && app.Image.String == b.Image && (!onPush || app.DeployOnPush) {
			out = append(out, app)
		}
	}
	return out, nil
}

// registryAuth is the credential to push with: the config's registry, with
// the password opened from the project's value of the secret it names. With
// no registry it is nil.
func (r *Runner) registryAuth(ctx context.Context, projectID int64, reg appconfig.Registry) (*docker.RegistryAuth, error) {
	if reg.Server == "" && reg.Username == "" {
		return nil, nil
	}
	auth := &docker.RegistryAuth{Server: reg.Server, Username: reg.Username}
	if reg.Password == "" {
		return auth, nil
	}
	name := desired.StoredSecretName(reg.Password)
	rows, err := db.New(r.Store.ReadDB()).GetSecretValues(ctx, db.GetSecretValuesParams{ProjectID: projectID, Names: []string{name}})
	if err != nil {
		return nil, fmt.Errorf("read the registry password: %w", err)
	}
	for _, row := range rows {
		if value, err := r.Vault.Open(projectID, row.Name, row.Nonce, row.Ciphertext); err == nil {
			auth.Password = value
			return auth, nil
		}
	}
	return nil, shown(fmt.Sprintf("Meridian has no value for %s, the registry password.", name))
}

// pinHostKey keeps key, the first the build server presented, unless a key
// was pinned meanwhile.
func (r *Runner) pinHostKey(ctx context.Context, serverID int64, key string) error {
	return r.Store.WriteTx(ctx, func(tx *sql.Tx) error {
		_, err := db.New(tx).PinServerHostKey(ctx, db.PinServerHostKeyParams{
			SshHostKey: sql.NullString{String: strings.TrimSpace(key), Valid: true},
			UpdatedAt:  store.Time{Time: r.now()}, ID: serverID,
		})
		if err != nil {
			return fmt.Errorf("pin the build server's host key: %w", err)
		}
		return nil
	})
}

// deploy asks for a deploy of b's tag on every destination with Deploy on
// push. It is true when it wrote to the log.
func (r *Runner) deploy(ctx context.Context, b db.Build, log *buildLog) bool {
	apps, err := r.appsOf(ctx, b, true)
	if err != nil {
		r.log().Error("find the destinations to deploy a build to", "build", b.ID, "error", err)
		return false
	}
	if len(apps) == 0 {
		return false
	}
	if r.Deploy == nil {
		r.log().Warn("a build is pushed but Meridian can't deploy it on push", "build", b.ID)
		return false
	}
	for _, app := range apps {
		name := app.Service
		if app.Destination != "" {
			name += " (" + app.Destination + ")"
		}
		if _, err := r.Deploy.DeployBuilt(ctx, app.ID, b.Tag); err != nil {
			reason := firstLine(log.redact(err.Error()))
			fmt.Fprintf(log, "Deploying %s to %s failed: %s\n", b.Tag, name, reason)
			r.log().Warn("deploy a pushed build", "build", b.ID, "app", app.ID, "error", reason)
			continue
		}
		fmt.Fprintf(log, "Deploying %s to %s.\n", b.Tag, name)
	}
	return true
}

// shown is an error in the words a build's page shows.
type shown string

func (s shown) Error() string { return string(s) }

// unreachable is a build server Meridian can't reach: the build fails, and
// the queue waits for the next try.
type unreachable string

func (u unreachable) Error() string { return string(u) }

// firstLine is text up to its first line break, trimmed.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(line)
}

// buildLog is a build's output: its last MaxBuildLogBytes, with secrets
// hidden.
type buildLog struct {
	mu      sync.Mutex
	buf     []byte
	dirty   bool
	secrets []string
}

// hide replaces secret wherever it is written from now on.
func (l *buildLog) hide(secret string) {
	if secret == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.secrets = append(l.secrets, secret)
}

// redact is text with every hidden secret replaced.
func (l *buildLog) redact(text string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.redactLocked(text)
}

func (l *buildLog) redactLocked(text string) string {
	for _, s := range l.secrets {
		text = strings.ReplaceAll(text, s, "[hidden]")
	}
	return text
}

func (l *buildLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, l.redactLocked(string(p))...)
	// Trimmed once it is twice the size kept, so each byte is copied at
	// most a couple of times.
	if len(l.buf) > 2*MaxBuildLogBytes {
		l.buf = append([]byte(nil), l.tail()...)
	}
	l.dirty = true
	return len(p), nil
}

// tail is the last MaxBuildLogBytes of buf, starting at a character.
func (l *buildLog) tail() []byte {
	if len(l.buf) <= MaxBuildLogBytes {
		return l.buf
	}
	cut := len(l.buf) - MaxBuildLogBytes
	for cut < len(l.buf) && !utf8.RuneStart(l.buf[cut]) {
		cut++
	}
	return l.buf[cut:]
}

func (l *buildLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return string(l.tail())
}

// takeDirty reports whether the log changed since it last said so.
func (l *buildLog) takeDirty() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	dirty := l.dirty
	l.dirty = false
	return dirty
}
