// Package kamalconfig runs parser/kamal-parse over files fetched from an
// infra repository, as the Rails app's KamalConfig did.
//
// ERB in a Kamal config is arbitrary Ruby from the infra repository. The
// parse happens in a fresh Ruby process with an empty environment, under a
// time limit, with a fresh directory of its own as its HOME and working
// directory, removed after it. In the image it also runs as its own user
// (MERIDIAN_PARSE_USER), through sudo, so it can read neither Meridian's
// database nor, through /proc, the environment of Meridian's process, where
// SECRET_KEY_BASE and the GitHub App's key live; that user can't write to its
// HOME, so it can leave nothing there for RubyGems or Bundler to load into a
// later parse. Without that user (development, tests) it runs as Meridian's
// own user. Only one parse runs at a time, and before and after each one
// whatever the parse user runs is killed and whatever it owns in the
// world-writable directories is deleted. See contributing/decisions.md,
// entries 1, 2, 3 and 48.
package kamalconfig

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bigint/meridian/server/internal/store"
)

// Timeout is how long a parse may take.
const Timeout = 60 * time.Second

// PassthroughEnv are the only variables of Meridian's environment the parse
// sees: where the gems are.
var PassthroughEnv = []string{"BUNDLE_PATH", "BUNDLE_WITHOUT", "BUNDLE_DEPLOYMENT", "BUNDLE_FROZEN", "BUNDLE_APP_CONFIG", "GEM_HOME", "GEM_PATH"}

const (
	// backstop is how long past the timeout the process group is killed. As
	// the parse user, `timeout` ends the parse first; without that user this
	// is the only limit.
	backstop = 5 * time.Second
	// pipeGrace is how long the pipes stay open after the parser exits, for
	// what it wrote. A child it left behind can't hold the parse open longer.
	pipeGrace = 2 * time.Second

	// A result longer than maxStdout is cut short, so it isn't JSON.
	maxStdout = 32 << 20
	maxStderr = 64 << 10

	// sudoEnv is sudo's own environment: started with none at all, sudo
	// 1.9.16 crashes.
	sudoEnv   = "PATH=/usr/bin:/bin"
	parsePath = "PATH=/usr/local/bin:/usr/bin:/bin"
)

// Variables so the tests can stand in for sudo and shorten the wait.
var (
	sudo = "/usr/bin/sudo"
	// sweepTimeout bounds each sudo of a sweep: sudo runs as root, so it
	// may not be ours to kill at the limit, only to leave behind.
	sweepTimeout = 5 * time.Second
)

// sweptDirs are the directories every user may write to, where a parse may
// leave files for a later one.
var sweptDirs = []string{"/tmp", "/var/tmp", "/dev/shm"}

// destinationName is a destination Kamal can name a file after.
var destinationName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Entry is one config to parse: a base config and its destination.
type Entry struct {
	Path        string  `json:"path"`
	Destination *string `json:"destination"` // nil: no destination
}

// Result is what the parser read from one Entry.
type Result struct {
	Path        string             `json:"path"`
	Destination *string            `json:"destination"`
	Service     string             `json:"service"`
	Image       string             `json:"image"`
	Roles       store.Roles        `json:"roles"`
	Accessories store.Accessories  `json:"accessories"`
	Hostnames   store.Strings      `json:"hostnames"`
	Secrets     store.Strings      `json:"secrets"`
	Labels      map[string]string  `json:"labels"`
	Error       *store.ConfigError `json:"error"` // set when this one config did not parse
}

// Error is the parser itself failing: nothing was parsed.
type Error struct{ Message string }

func (e *Error) Error() string { return e.Message }

// Runner runs kamal-parse.
type Runner struct {
	Dir       string              // absolute; holds kamal-parse, Gemfile and Gemfile.lock
	Ruby      string              // absolute path of ruby; "" makes every parse fail with a message
	ParseUser string              // MERIDIAN_PARSE_USER; "" runs the parse as this user
	Getenv    func(string) string // read only for PassthroughEnv
	Timeout   time.Duration       // 0 means Timeout
	Log       *slog.Logger        // where a sweep that failed is told; nil: nowhere
}

func (r *Runner) log() *slog.Logger {
	if r.Log == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return r.Log
}

// slot lets one parse run at a time across the server. The sweep after a
// parse kills everything the parse user runs, which would include another
// parse.
var slot = make(chan struct{}, 1)

// Parse parses entries, each a config among files (path to content), and
// returns one Result per entry, in order. A config that doesn't parse has its
// Result's Error set; an *Error means the parser itself failed. When ctx ends
// the parse is killed and ctx's error returned.
func (r *Runner) Parse(ctx context.Context, files map[string]string, entries []Entry) ([]Result, error) {
	// Sorted, so the path refused is the same every time.
	for _, p := range slices.Sorted(maps.Keys(files)) {
		if !InsideCheckout(p) {
			return nil, &Error{"Refusing path outside checkout: " + p}
		}
	}
	// Kamal opens each entry's path itself: one that isn't a file sent could
	// read any file the parse can.
	for _, e := range entries {
		if _, ok := files[e.Path]; !ok {
			return nil, &Error{"Refusing config not among the files: " + e.Path}
		}
		// Kamal reads config/deploy.<destination>.yml: a destination that isn't
		// a plain name could point elsewhere. Sync never sends one.
		if d := e.Destination; d != nil && *d != "" && !destinationName.MatchString(*d) {
			return nil, &Error{fmt.Sprintf("Refusing destination %q: one is letters, digits, _ and -", *d)}
		}
	}
	if r.Ruby == "" {
		return nil, &Error{"Ruby isn't installed: Meridian needs it to read Kamal configs"}
	}
	if entries == nil {
		entries = []Entry{}
	}
	input, err := json.Marshal(struct {
		Files   map[string]string `json:"files"`
		Configs []Entry           `json:"configs"`
	}{files, entries})
	if err != nil {
		return nil, fmt.Errorf("encode parser input: %w", err)
	}

	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-slot }()
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	output, err := r.run(ctx, input)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Configs *[]Result `json:"configs"`
	}
	if json.Unmarshal(output, &parsed) != nil || parsed.Configs == nil || len(*parsed.Configs) != len(entries) {
		return nil, &Error{"The parser exited without a result"}
	}
	return *parsed.Configs, nil
}

// InsideCheckout reports whether path, relative to a checkout, stays inside
// it: the check kamal-parse makes where it writes the files.
func InsideCheckout(p string) bool {
	if p == "" || path.IsAbs(p) || strings.HasPrefix(p, "~") || strings.ContainsRune(p, 0) {
		return false
	}
	return strings.HasPrefix(path.Join("/checkout", p), "/checkout/")
}

// Version is the kamal version in dir/Gemfile.lock.
func Version(dir string) (string, error) {
	f, err := os.Open(filepath.Join(dir, "Gemfile.lock"))
	if err != nil {
		return "", fmt.Errorf("read the parser's lockfile: %w", err)
	}
	defer f.Close()
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		if v, ok := strings.CutPrefix(lines.Text(), "    kamal ("); ok && strings.HasSuffix(v, ")") {
			return strings.TrimSuffix(v, ")"), nil
		}
	}
	if err := lines.Err(); err != nil {
		return "", fmt.Errorf("read the parser's lockfile: %w", err)
	}
	return "", fmt.Errorf("no kamal in %s", filepath.Join(dir, "Gemfile.lock"))
}

func (r *Runner) timeout() time.Duration {
	if r.Timeout == 0 {
		return Timeout
	}
	return r.Timeout
}

// seconds is the timeout in whole seconds, rounded up and at least one:
// `timeout` takes 0 as no limit at all.
func (r *Runner) seconds() int {
	return max(1, int(math.Ceil(r.timeout().Seconds())))
}

// run runs the parser once over input and returns its stdout. Whatever the
// outcome, what the parse left is swept before it returns; with a parse user,
// also before it starts, should an earlier sweep have failed.
func (r *Runner) run(ctx context.Context, input []byte) ([]byte, error) {
	if r.ParseUser != "" {
		r.sweepUser(nil)
	}
	home, err := r.makeHome()
	if err != nil {
		return nil, &Error{"Couldn't make the parse's directory: " + err.Error()}
	}
	// Deferred first, so it runs after the sweep.
	defer func() {
		if err := os.RemoveAll(home); err != nil {
			r.log().Warn("couldn't remove the parse's directory")
		}
	}()

	env, argv := r.command(home)
	var stdout, stderr tail
	stdout.limit, stdout.head = maxStdout, true
	stderr.limit = maxStderr
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Dir = home
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = pipeGrace

	timeout := r.timeout()
	started := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, &Error{"Couldn't start the parser: " + err.Error()}
	}
	swept := false
	sweep := func() {
		if !swept {
			swept = true
			r.sweep(cmd.Process)
		}
	}
	defer sweep()

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	limit := time.NewTimer(timeout + backstop)
	defer limit.Stop()

	var waitErr error
	select {
	case waitErr = <-done:
	case <-limit.C:
		return nil, r.stop(sweep, done, r.timedOut())
	case <-ctx.Done():
		return nil, r.stop(sweep, done, ctx.Err())
	}
	elapsed := time.Since(started)

	state := cmd.ProcessState
	if state == nil {
		return nil, fmt.Errorf("run parser: %w", waitErr)
	}
	// Pipes held open by a child the parse left behind were closed under it.
	// That is no failure of the parse's own.
	if waitErr != nil && !errors.Is(waitErr, exec.ErrWaitDelay) {
		var exit *exec.ExitError
		if !errors.As(waitErr, &exit) {
			return nil, fmt.Errorf("run parser: %w", waitErr)
		}
	}
	if !state.Success() {
		// `timeout` ended it: sudo passes the KILL on, and dies of it too.
		if elapsed >= timeout {
			return nil, r.timedOut()
		}
		if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return nil, &Error{fmt.Sprintf("Parser was killed by signal %d", int(status.Signal()))}
		}
		return nil, &Error{"Parser failed: " + lastLines(stderr.String(), 3)}
	}
	return stdout.Bytes(), nil
}

// stop sweeps a parse that is still running and waits, for a while, for it to
// end; then it returns err. A parse that doesn't end even so, such as a sudo
// that can't be woken, is given up on: err becomes an *Error, so the sync
// records it, and the parse slot is free again.
func (r *Runner) stop(sweep func(), done <-chan error, err error) error {
	sweep()
	select {
	case <-done:
		return err
	case <-time.After(sweepTimeout + pipeGrace):
		r.log().Error("the parser didn't stop after its sweep; left behind")
		return &Error{"The parser didn't stop when it was told to"}
	}
}

func (r *Runner) timedOut() error {
	return &Error{fmt.Sprintf("Parsing timed out after %d seconds", r.seconds())}
}

// makeHome is a fresh directory for one parse, its HOME and its working
// directory. As this user, it is private. For the parse user it is one the
// parse can enter and can't write to: a HOME it could write to would let it
// leave a gem there that RubyGems loads into the next parse.
func (r *Runner) makeHome() (string, error) {
	dir, err := os.MkdirTemp("", "meridian-home-")
	if err != nil {
		return "", err
	}
	if r.ParseUser != "" {
		if err := os.Chmod(dir, 0o555); err != nil {
			os.Remove(dir)
			return "", err
		}
	}
	return dir, nil
}

// command is the environment the process starts with and its argv. sudo
// resets the environment itself, so with a parse user the parse's goes on
// the command line, through env, and sudo itself gets only PATH.
func (r *Runner) command(home string) (env, argv []string) {
	for _, k := range PassthroughEnv {
		if r.Getenv == nil {
			break
		}
		if v := r.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	env = append(env,
		"BUNDLE_GEMFILE="+filepath.Join(r.Dir, "Gemfile"),
		parsePath,
		"HOME="+home,
		"LANG=C.UTF-8",
	)
	ruby := []string{r.Ruby, "-rbundler/setup", filepath.Join(r.Dir, "kamal-parse")}
	if r.ParseUser == "" {
		return env, ruby
	}

	argv = []string{sudo, "--non-interactive", "--user=" + r.ParseUser, "/usr/bin/env", "--ignore-environment"}
	argv = append(argv, env...)
	argv = append(argv, "/usr/bin/timeout", "--signal=KILL", strconv.Itoa(r.seconds()))
	return []string{sudoEnv}, append(argv, ruby...)
}

// sweep ends what the parse left. As the parse user, that is everything the
// user runs, and every file it owns where everyone may write: one parse runs
// at a time, and nothing else runs as that user. Without one, the parse's
// process group, and the parse itself, which may have moved to another group:
// killing everything this user runs would kill everything the developer runs.
func (r *Runner) sweep(parse *os.Process) {
	// Another user's processes are not ours to signal (EPERM), and they may
	// be gone (ESRCH).
	_ = syscall.Kill(-parse.Pid, syscall.SIGKILL)
	_ = parse.Kill()
	if r.ParseUser == "" {
		return
	}
	r.sweepUser(func() {
		// A parse that stops `timeout` (SIGSTOP) stops sudo with it. Debian's
		// sudo keeps our real UID, so the SIGKILL above ends it; a sudo that
		// takes root's as well would stay stopped, unable to end, until it
		// runs again. Any process of the same session may send it SIGCONT.
		_ = syscall.Kill(parse.Pid, syscall.SIGCONT)
	})
}

// sweepUser kills everything the parse user runs, calls killed, then deletes
// every file that user owns in sweptDirs. Each step's sudo is waited for at
// most sweepTimeout; a step that fails is logged, in fixed words.
func (r *Runner) sweepUser(killed func()) {
	// procps-ng 4.0.4's kill takes -1 for a PID only after "--".
	r.asParseUser("end processes", "kill", "-KILL", "--", "-1")
	if killed != nil {
		killed()
	}
	find := append(append([]string{"find"}, sweptDirs...), "-mindepth", "1", "-user", r.ParseUser, "-delete")
	r.asParseUser("delete files", find...)
}

// asParseUser runs a command as the parse user, through the one command
// sudoers lets Meridian run as that user, and waits for it at most
// sweepTimeout. step names it in the log.
func (r *Runner) asParseUser(step string, args ...string) {
	cmd := exec.Command(sudo, append([]string{"--non-interactive", "--user=" + r.ParseUser, "/usr/bin/env"}, args...)...)
	cmd.Env = []string{sudoEnv}
	cmd.Dir = "/"
	if cmd.Start() != nil {
		r.log().Error("parse sweep couldn't start", "step", step)
		return
	}
	// sudo runs as root, so it may not be ours to kill at the limit: stop
	// waiting for it instead, and let it be reaped when it ends.
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			status := -1
			if exit, ok := errors.AsType[*exec.ExitError](err); ok {
				status = exit.ExitCode()
			}
			r.log().Error("parse sweep failed", "step", step, "status", status)
		}
	case <-time.After(sweepTimeout):
		r.log().Error("parse sweep timed out; left behind", "step", step)
	}
}

// tail keeps at most limit bytes of what is written to it: the first (head)
// or the last. It never fails a write, so the process writing is never cut
// off by it.
type tail struct {
	limit int
	head  bool
	buf   []byte
}

func (t *tail) Write(p []byte) (int, error) {
	if t.head {
		if room := t.limit - len(t.buf); room > 0 {
			t.buf = append(t.buf, p[:min(room, len(p))]...)
		}
		return len(p), nil
	}
	t.buf = append(t.buf, p...)
	if len(t.buf) > 2*t.limit {
		t.buf = append(t.buf[:0], t.buf[len(t.buf)-t.limit:]...)
	}
	return len(p), nil
}

func (t *tail) Bytes() []byte {
	if !t.head && len(t.buf) > t.limit {
		return t.buf[len(t.buf)-t.limit:]
	}
	return t.buf
}

func (t *tail) String() string { return string(t.Bytes()) }

// lastLines is the last n lines of s, trimmed.
func lastLines(s string, n int) string {
	lines := strings.SplitAfter(s, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.TrimSpace(strings.Join(lines[max(0, len(lines)-n):], ""))
}
