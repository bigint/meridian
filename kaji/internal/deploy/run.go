package deploy

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/docker"
)

// Docker is what the runner needs from a host's Docker Engine;
// *docker.Client implements it.
type Docker interface {
	EnsureNetwork(ctx context.Context, name, subnet string) error
	Pull(ctx context.Context, ref string, auth *docker.RegistryAuth) error
	ImageID(ctx context.Context, ref string) (string, error)
	Create(ctx context.Context, name string, spec docker.ContainerSpec) (string, error)
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string, timeout time.Duration) error
	Remove(ctx context.Context, id string) error
	Rename(ctx context.Context, id, name string) error
	Inspect(ctx context.Context, idOrName string) (docker.Container, error)
	List(ctx context.Context, labels map[string]string, all bool) ([]docker.Container, error)
	Exec(ctx context.Context, container string, cmd []string) (int, string, error)
}

var _ Docker = (*docker.Client)(nil)

// Options configures Run.
type Options struct {
	Version string
	// Digest, when set, pins the pull: the image is pulled as
	// image@digest, so a tag moved since the build can't swap it.
	Digest     string
	ToriiImage string
	// Holder names who holds the deploy lock, shown to anyone who finds it.
	Holder string
	// Parallel is how many hosts deploy at once; zero means 10.
	Parallel int
	// Getenv reads secrets; nil means os.Getenv.
	Getenv func(string) string
	// Connect opens a host's Docker; the returned func closes it.
	Connect func(ctx context.Context, host string) (Docker, func() error, error)
	// Out receives progress lines; nil discards them.
	Out io.Writer
	// Settle is how long a role without HTTP must stay running after start;
	// zero means 5s.
	Settle time.Duration
}

const (
	network         = "meridian"
	toriiName       = "torii"
	defaultParallel = 10
	defaultSettle   = 5 * time.Second
	pullTimeout     = 10 * time.Minute
	stopTimeout     = 30 * time.Second
	// execSlack is added to a role's health timeout to bound torii deploy.
	execSlack = 60 * time.Second
	// waitMargin is how much sooner than the exec bound torii deploy --wait
	// ends, so Torii gives up, and so does not switch, before Kaji does.
	waitMargin = 15 * time.Second
	// cleanupTimeout bounds removing a failed container, on a context that
	// survives the deploy's cancellation.
	cleanupTimeout = 60 * time.Second
)

// Package vars so tests can shorten them.
var (
	healthInterval      = time.Second
	workerHealthTimeout = 30 * time.Second
	toriiReadyInterval  = 500 * time.Millisecond
	toriiReadyTimeout   = 15 * time.Second
)

// Run deploys cfg at o.Version to every host. Hosts already deployed stay
// deployed when another fails; the error lists every failed host as
// "<host>: <reason>", one per line, sorted by host.
func Run(ctx context.Context, cfg *appconfig.Config, o Options) error {
	o, err := o.normalize()
	if err != nil {
		return err
	}
	r, err := newRunner(cfg, o, cfg.Secrets())
	if err != nil {
		return err
	}
	return eachHost(ctx, cfg.Hosts(), o, r.host)
}

// RunHost deploys cfg at o.Version to one host, on a Docker the caller
// already holds. o.Connect is not used. It reads only the secrets the roles
// on host need (cfg.RoleSecrets), not those of other hosts' roles or of
// accessories.
func RunHost(ctx context.Context, cfg *appconfig.Config, host string, d Docker, o Options) error {
	r, err := newRunner(cfg, o.withDefaults(), cfg.RoleSecrets(host))
	if err != nil {
		return err
	}
	return r.host(ctx, host, d)
}

// newRunner checks the version and reads the named secrets.
func newRunner(cfg *appconfig.Config, o Options, names []string) (*runner, error) {
	if o.Version == "" {
		return nil, errors.New("deploy: no version")
	}
	secrets, err := readSecrets(o, names)
	if err != nil {
		return nil, err
	}
	return &runner{cfg: cfg, o: o, secrets: secrets, out: &syncWriter{w: o.Out}}, nil
}

// normalize fills Options defaults and checks what every command that
// connects to hosts needs.
func (o Options) normalize() (Options, error) {
	o = o.withDefaults()
	if o.Connect == nil {
		return o, errors.New("deploy: no Connect")
	}
	return o, nil
}

// withDefaults fills Options defaults.
func (o Options) withDefaults() Options {
	if o.Getenv == nil {
		o.Getenv = os.Getenv
	}
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.Parallel <= 0 {
		o.Parallel = defaultParallel
	}
	if o.Settle <= 0 {
		o.Settle = defaultSettle
	}
	return o
}

// registryPassword is a registry password as docker login --password-stdin
// takes it: without the line ending a secret stored from a file often keeps.
func registryPassword(v string) string { return strings.TrimRight(v, "\r\n") }

// readSecrets reads names with o.Getenv; every empty one is reported at once.
func readSecrets(o Options, names []string) (map[string]string, error) {
	var missing []string
	secrets := map[string]string{}
	for _, name := range names {
		v := o.Getenv(name)
		if v == "" {
			missing = append(missing, name)
		}
		secrets[name] = v
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return nil, fmt.Errorf("missing secrets: %s", strings.Join(missing, ", "))
	}
	return secrets, nil
}

// eachHost runs fn on every host, at most o.Parallel at a time, each on its
// own Docker connection. Hosts that succeed stay done when another fails; the
// error lists every failed host as "<host>: <reason>", one per line, sorted
// by host.
func eachHost(ctx context.Context, hosts []string, o Options, fn func(ctx context.Context, host string, d Docker) error) error {
	if slices.Contains(hosts, appconfig.AllNodes) {
		return errors.New(`hosts: ["*"] is for kaji node; Meridian expands it`)
	}
	var (
		mu     sync.Mutex
		failed = map[string]error{}
		wg     sync.WaitGroup
		sem    = make(chan struct{}, o.Parallel)
	)
	for _, host := range hosts {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			err := func() error {
				d, closeFn, err := o.Connect(ctx, host)
				if err != nil {
					return err
				}
				defer func() { _ = closeFn() }()
				return fn(ctx, host, d)
			}()
			if err != nil {
				mu.Lock()
				failed[host] = err
				mu.Unlock()
			}
		}()
	}
	wg.Wait()

	if len(failed) == 0 {
		return nil
	}
	var lines []string
	for _, h := range slices.Sorted(maps.Keys(failed)) {
		lines = append(lines, h+": "+failed[h].Error())
	}
	return errors.New(strings.Join(lines, "\n"))
}

type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) printf(format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fmt.Fprintf(s.w, format+"\n", args...)
}

type runner struct {
	cfg     *appconfig.Config
	o       Options
	secrets map[string]string
	out     *syncWriter
}

func (r *runner) say(host, format string, args ...any) {
	r.out.printf(host+": "+format, args...)
}

// host runs the whole deploy on one host.
func (r *runner) host(ctx context.Context, host string, d Docker) (err error) {
	pctx, cancel := context.WithTimeout(ctx, pullTimeout)
	err = d.Pull(pctx, r.o.ToriiImage, nil)
	cancel()
	if err != nil {
		return err
	}

	release, err := takeLock(ctx, d, r.cfg.App, r.cfg.Destination, r.o.ToriiImage, r.o.Holder)
	if err != nil {
		return err
	}
	defer func() {
		if rerr := release(); err == nil {
			err = rerr
		}
	}()

	if err := d.EnsureNetwork(ctx, network, ""); err != nil {
		return err
	}
	if err := r.ensureTorii(ctx, d, host); err != nil {
		return err
	}

	ref := r.cfg.Image + ":" + r.o.Version
	if r.o.Digest != "" {
		ref = r.cfg.Image + "@" + r.o.Digest
	}
	var auth *docker.RegistryAuth
	if r.cfg.Registry.Server != "" {
		auth = &docker.RegistryAuth{
			Server:   r.cfg.Registry.Server,
			Username: r.cfg.Registry.Username,
			Password: registryPassword(r.o.Getenv(r.cfg.Registry.Password)),
		}
	}
	pctx, cancel = context.WithTimeout(ctx, pullTimeout)
	err = d.Pull(pctx, ref, auth)
	cancel()
	if err != nil {
		return err
	}
	r.say(host, "pulled %s", ref)
	imageID, err := d.ImageID(ctx, ref)
	if err != nil {
		return err
	}

	var existing []docker.Container
	for _, role := range r.cfg.Roles {
		if !role.RunsOn(host) {
			continue
		}
		cs, err := d.List(ctx, map[string]string{
			"service":     r.cfg.App,
			"role":        role.Name,
			"destination": r.cfg.Destination,
		}, true)
		if err != nil {
			return err
		}
		existing = append(existing, cs...)
	}

	hashes := map[string]string{}
	for _, role := range r.cfg.Roles {
		if role.RunsOn(host) {
			hashes[role.Name] = specHash(r.spec(ref, role))
		}
	}

	for _, p := range Plan(r.cfg, host, r.o.Version, imageID, hashes, existing) {
		if err := r.role(ctx, d, host, ref, p, existing); err != nil {
			return err
		}
	}
	r.say(host, "done")
	return nil
}

// ensureTorii boots the proxy if it is missing and starts it if it is stopped.
// It never replaces a running one: upgrading Torii is a command of its own.
func (r *runner) ensureTorii(ctx context.Context, d Docker, host string) error {
	c, err := d.Inspect(ctx, toriiName)
	if errors.Is(err, docker.ErrNotFound) {
		id, err := d.Create(ctx, toriiName, toriiSpec(r.o.ToriiImage))
		if err != nil {
			return err
		}
		if err := d.Start(ctx, id); err != nil {
			return err
		}
		r.say(host, "started %s", toriiName)
		return waitTorii(ctx, d)
	}
	if err != nil {
		return err
	}
	if c.State != "running" {
		if err := d.Start(ctx, c.ID); err != nil {
			return err
		}
		r.say(host, "started %s", toriiName)
		return waitTorii(ctx, d)
	}
	return nil
}

// waitTorii polls torii list until it succeeds, so a freshly started proxy
// has its control socket up before the first torii deploy.
func waitTorii(ctx context.Context, d Docker) error {
	wctx, cancel := context.WithTimeout(ctx, toriiReadyTimeout)
	defer cancel()
	for {
		code, out, err := d.Exec(wctx, toriiName, []string{"torii", "list"})
		if err == nil && code == 0 {
			return nil
		}
		if err == nil {
			err = fmt.Errorf("exit %d: %s", code, strings.TrimRight(out, "\n"))
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if serr := sleep(wctx, toriiReadyInterval); serr != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%s not ready after %s: torii list: %w", toriiName, toriiReadyTimeout, err)
		}
	}
}

// toriiSpec is how the proxy container is created, on deploy and on upgrade.
func toriiSpec(image string) docker.ContainerSpec {
	return docker.ContainerSpec{
		Image:   image,
		Ports:   []string{"80:80", "443:443"},
		Volumes: []string{"torii_state:/var/lib/torii", "torii_run:/run/torii"},
		Network: network,
	}
}

// role deploys one role. On failure the new container is stopped and removed
// and nothing old is touched.
func (r *runner) role(ctx context.Context, d Docker, host, ref string, p RolePlan, existing []docker.Container) error {
	role := p.Role
	var id string
	if p.Keep {
		for _, c := range existing {
			if c.Name == p.Name && c.State == "running" {
				id = c.ID
			}
		}
	} else {
		if p.Rename != nil {
			to := fmt.Sprintf("%s_replaced_%d", p.Name, time.Now().Unix())
			if err := d.Rename(ctx, p.Rename.ID, to); err != nil {
				return err
			}
		}
		var err error
		id, err = d.Create(ctx, p.Name, r.spec(ref, role))
		if err != nil {
			return err
		}
		if err := r.start(ctx, d, id, role); err != nil {
			discard(ctx, d, id)
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		r.say(host, "started %s", p.Name)
	}

	if role.HTTP != nil {
		target, err := r.switchTorii(ctx, d, id, p.Name, role)
		if err != nil {
			var live *liveError
			if !p.Keep && !errors.As(err, &live) {
				discard(ctx, d, id)
			}
			return err
		}
		r.say(host, "switched %s to %s", Service(r.cfg.App, role.Name, r.cfg.Destination), target)
	}

	for _, c := range p.Stop {
		if err := d.Stop(ctx, c.ID, stopTimeout); err != nil {
			return fmt.Errorf("stop %s: %w", c.Name, err)
		}
	}
	for _, c := range p.Prune {
		if err := d.Remove(ctx, c.ID); err != nil {
			return fmt.Errorf("remove %s: %w", c.Name, err)
		}
	}
	return nil
}

// start starts a new container and, for a role without HTTP, waits until it
// has stayed up for Settle and, if the image has a health check, is healthy.
func (r *runner) start(ctx context.Context, d Docker, id string, role appconfig.Role) error {
	if err := d.Start(ctx, id); err != nil {
		return err
	}
	if role.HTTP != nil {
		return nil // Torii health-checks it
	}
	if err := sleep(ctx, r.o.Settle); err != nil {
		return err
	}
	c, err := d.Inspect(ctx, id)
	if err != nil {
		return err
	}
	if c.State != "running" {
		return fmt.Errorf("container %s after start", c.State)
	}
	if c.Health == "" {
		return nil
	}
	deadline := time.Now().Add(workerHealthTimeout)
	for {
		switch c.Health {
		case "healthy":
			return nil
		case "unhealthy":
			return errors.New("container is unhealthy")
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("container not healthy after %s (%s)", workerHealthTimeout, c.Health)
		}
		if err := sleep(ctx, healthInterval); err != nil {
			return err
		}
		if c, err = d.Inspect(ctx, id); err != nil {
			return err
		}
		if c.State != "running" {
			return fmt.Errorf("container %s while waiting for health", c.State)
		}
	}
}

// switchTorii points the role's Torii service at container id. Torii
// health-checks the target before switching; a non-zero exit is a failure
// carrying Torii's output.
func (r *runner) switchTorii(ctx context.Context, d Docker, id, name string, role appconfig.Role) (string, error) {
	h := role.HTTP
	short := id
	if len(short) > 12 {
		short = short[:12]
	}
	target := short + ":" + strconv.Itoa(role.Port)
	service := Service(r.cfg.App, role.Name, r.cfg.Destination)
	cmd := []string{"torii", "deploy", service, "--target", target}
	for _, host := range h.Hosts {
		cmd = append(cmd, "--host", host)
	}
	if h.TLS {
		cmd = append(cmd, "--tls")
	}
	cmd = append(cmd, "--health-path", h.HealthPath, "--health-timeout", h.HealthTimeout.String())
	for _, hdr := range h.LogRequestHeaders {
		cmd = append(cmd, "--log-request-header", hdr)
	}
	// Docker does not kill an exec when its client goes away, so Torii must
	// give up on its own, before Kaji does: a request Torii has dropped
	// cannot switch to a container Kaji is about to discard.
	bound := h.HealthTimeout + execSlack
	cmd = append(cmd, "--wait", (bound - waitMargin).String())

	ectx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	code, out, err := d.Exec(ectx, toriiName, cmd)
	switch {
	case err != nil:
		// The exec may still be running in Torii after the client gave up,
		// so the outcome is unknown.
		err = fmt.Errorf("torii deploy %s: %w", service, err)
	case code != 0:
		// A non-zero exit is not proof that Torii did not switch: --wait can
		// run out while the old target drains, after the swap.
		err = fmt.Errorf("torii deploy %s: exit %d: %s", service, code, strings.TrimRight(out, "\n"))
	default:
		return target, nil
	}
	// Ask Torii what it routes to now before the caller discards anything.
	current, found, lerr := toriiTarget(ctx, d, service)
	switch {
	case lerr != nil:
		return "", &liveError{fmt.Errorf("%w; outcome unknown (torii list: %v); kept new container %s at %s; run 'torii list' on the host to see which target is serving",
			err, lerr, name, target)}
	case found && current == target:
		return "", &liveError{fmt.Errorf("deploy interrupted after Torii switched %s to %s; the new version is serving, old versions were not stopped; rerun to finish",
			service, target)}
	}
	return "", err
}

// spec is the container spec for a new container of role.
func (r *runner) spec(ref string, role appconfig.Role) docker.ContainerSpec {
	labels := maps.Clone(r.cfg.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	maps.Copy(labels, Labels(r.cfg.App, role.Name, r.cfg.Destination, r.o.Version))

	env := map[string]string{}
	maps.Copy(env, r.cfg.Env.Clear)
	maps.Copy(env, role.Env.Clear)
	for _, entry := range slices.Concat(r.cfg.Env.Secret, role.Env.Secret) {
		name, source := appconfig.SecretRef(entry)
		env[name] = r.secrets[source]
	}
	var envList []string
	for _, k := range slices.Sorted(maps.Keys(env)) {
		envList = append(envList, k+"="+env[k])
	}

	s := docker.ContainerSpec{
		Image:   ref,
		Cmd:     role.Cmd,
		Env:     envList,
		Labels:  labels,
		Volumes: r.cfg.Volumes,
		Network: network,
		Restart: role.Restart,
	}
	s.Labels[SpecHashLabel] = specHash(s)
	return s
}

// specHash is the sha256 hex of s as JSON with Labels emptied, so it covers
// the image, command, env (secret values included), volumes and network.
func specHash(s docker.ContainerSpec) string {
	s.Labels = nil
	b, _ := json.Marshal(s)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// liveError is a failure after which the new container must stay: Torii
// routes to it, or may.
type liveError struct{ error }

func (e *liveError) Unwrap() error { return e.error }

// listTimeout bounds asking Torii for its routes after an interrupted deploy.
const listTimeout = 30 * time.Second

// toriiTarget returns the target Torii routes service to, on a context of its
// own so it works after ctx is cancelled. found is false when Torii does not
// know the service. torii list prints "name\ttarget\thosts[ tls]" lines.
func toriiTarget(ctx context.Context, d Docker, service string) (target string, found bool, err error) {
	lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), listTimeout)
	defer cancel()
	code, out, err := d.Exec(lctx, toriiName, []string{"torii", "list"})
	if err != nil {
		return "", false, err
	}
	if code != 0 {
		return "", false, fmt.Errorf("exit %d: %s", code, strings.TrimRight(out, "\n"))
	}
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if len(f) >= 2 && f[0] == service {
			return f[1], true, nil
		}
	}
	return "", false, nil
}

// discard stops and removes a failed new container, even when ctx is done.
func discard(ctx context.Context, d Docker, id string) {
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()
	_ = d.Stop(cctx, id, stopTimeout)
	_ = d.Remove(cctx, id)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
