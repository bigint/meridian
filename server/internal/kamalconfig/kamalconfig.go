// Package kamalconfig runs parser/kamal-parse over files fetched from an
// infra repository, as the Rails app's KamalConfig did.
//
// ERB in a Kamal config is arbitrary Ruby from the infra repository. The
// parse happens in a fresh Ruby process with an empty environment, in a
// temporary directory, under a time limit. In the image it also runs as its
// own user (MERIDIAN_PARSE_USER), through sudo, so it can read neither
// Meridian's database nor, through /proc, the environment of Meridian's
// process, where SECRET_KEY_BASE and the GitHub App's key live. Without that
// user (development, tests) it runs as Meridian's own user. Only one parse
// runs at a time, and after each one whatever it left running is killed.
// See contributing/decisions.md, entries 1, 2, 3 and 48.
package kamalconfig

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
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
	// sweepTimeout bounds the sudo that kills what the parse user left.
	sweepTimeout = 5 * time.Second

	// A result longer than maxStdout is cut short, so it isn't JSON.
	maxStdout = 32 << 20
	maxStderr = 64 << 10

	// sudoPath is sudo's own environment: started with none at all, sudo
	// 1.9.16 crashes.
	sudoPath  = "PATH=/usr/bin:/bin"
	parsePath = "PATH=/usr/local/bin:/usr/bin:/bin"
)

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

// run runs the parser once over input and returns its stdout. Whatever the
// outcome, what the parse left running is killed before it returns.
func (r *Runner) run(ctx context.Context, input []byte) ([]byte, error) {
	env, argv := r.command()
	var stdout, stderr tail
	stdout.limit, stdout.head = maxStdout, true
	stderr.limit = maxStderr
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = env
	cmd.Dir = os.TempDir()
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = pipeGrace

	timeout := r.timeout()
	started := time.Now()
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start parser: %w", err)
	}
	defer r.sweep(cmd.Process)

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	limit := time.NewTimer(timeout + backstop)
	defer limit.Stop()

	var waitErr error
	select {
	case waitErr = <-done:
	case <-limit.C:
		r.sweep(cmd.Process)
		<-done
		return nil, r.timedOut()
	case <-ctx.Done():
		r.sweep(cmd.Process)
		<-done
		return nil, ctx.Err()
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

func (r *Runner) timedOut() error {
	return &Error{fmt.Sprintf("Parsing timed out after %d seconds", int(r.timeout().Seconds()))}
}

// command is the environment the process starts with and its argv. sudo
// resets the environment itself, so with a parse user the parse's goes on
// the command line, through env, and sudo itself gets only PATH.
func (r *Runner) command() (env, argv []string) {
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
		"HOME="+os.TempDir(),
		"LANG=C.UTF-8",
	)
	ruby := []string{r.Ruby, "-rbundler/setup", filepath.Join(r.Dir, "kamal-parse")}
	if r.ParseUser == "" {
		return env, ruby
	}

	argv = []string{"/usr/bin/sudo", "--non-interactive", "--user=" + r.ParseUser, "/usr/bin/env", "--ignore-environment"}
	argv = append(argv, env...)
	argv = append(argv, "/usr/bin/timeout", "--signal=KILL", strconv.Itoa(int(r.timeout().Seconds())))
	return []string{sudoPath}, append(argv, ruby...)
}

// sweep kills what the parse left running. As the parse user, that is
// everything the user runs: one parse runs at a time, and nothing else runs
// as that user. Without one, the parse's process group, and the parse itself,
// which may have moved to another group: killing everything this user runs
// would kill everything the developer runs.
func (r *Runner) sweep(parse *os.Process) {
	// Another user's processes are not ours to signal (EPERM), and they may
	// be gone (ESRCH).
	_ = syscall.Kill(-parse.Pid, syscall.SIGKILL)
	_ = parse.Kill()
	if r.ParseUser == "" {
		return
	}
	// procps-ng 4.0.4's kill takes -1 for a PID only after "--".
	cmd := exec.Command("/usr/bin/sudo", "--non-interactive", "--user="+r.ParseUser, "/usr/bin/env", "kill", "-KILL", "--", "-1")
	cmd.Env = []string{sudoPath}
	cmd.Dir = os.TempDir()
	if cmd.Start() != nil {
		return
	}
	// sudo runs as root, so it can't be killed at the limit: stop waiting
	// for it instead, and let it be reaped when it ends.
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(sweepTimeout):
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
