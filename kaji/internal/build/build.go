// Package build is `kaji build`: it claims build jobs from Meridian, builds
// each commit with BuildKit (a Dockerfile, or a Railpack plan when there is
// none), pushes the image to the builder's registry, streams the build log
// and reports the image's digest.
package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/bigint/meridian/kaji/nodeapi"
)

// Version is the kaji version, sent in the User-Agent. main sets it.
var Version = "dev"

const (
	// MaxLogPost is the most log text one POST /agent/builds/{id}/log takes.
	MaxLogPost = 64 << 10
	// maxPending is the most unsent log a builder keeps while Meridian
	// can't be reached; Meridian keeps only the last 1 MiB anyway.
	maxPending = 1 << 20

	defaultLogEvery = time.Second
	requestTimeout  = 30 * time.Second
	sourceTimeout   = 10 * time.Minute
	finishAttempts  = 5
	finishBackoff   = 3 * time.Second
	// waitDelay bounds waiting for a killed command's output pipes.
	waitDelay = 5 * time.Second
	// tokenEnv is kept from the commands a build runs: they run code from
	// the repository.
	tokenEnv = "MERIDIAN_TOKEN"
)

// Builder claims and runs build jobs, one at a time.
type Builder struct {
	URL, Token string
	Client     *http.Client // no overall timeout: each request sets its own
	// Env is added to the commands' environment, which is kaji build's own
	// without MERIDIAN_TOKEN; BUILDKIT_HOST goes here.
	Env []string
	// WorkDir holds each build's checkout while it runs; "" is the system's
	// temporary directory.
	WorkDir string
	Out     io.Writer // kaji build's own log
	// LogEvery is how often the build log is sent, and the build checked
	// for cancellation; zero means 1s.
	LogEvery time.Duration
}

func (b *Builder) logf(format string, args ...any) {
	if b.Out != nil {
		fmt.Fprintf(b.Out, "kaji build: "+format+"\n", args...)
	}
}

// Run claims a job every every until ctx ends, building each one it gets.
// A failed claim is logged and tried again on time.
func (b *Builder) Run(ctx context.Context, every time.Duration) error {
	for {
		claimed, err := b.Once(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			b.logf("%v", err)
		}
		if claimed {
			continue
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(every):
		}
	}
}

// Once claims one job and builds it. claimed is false when Meridian had
// none. A build that fails is reported to Meridian, not returned; err is a
// claim or report that didn't reach Meridian.
func (b *Builder) Once(ctx context.Context) (claimed bool, err error) {
	job, ok, err := b.claim(ctx)
	if err != nil || !ok {
		return false, err
	}
	b.logf("build %d: %s at %s as %s", job.ID, job.Repo, job.Commit, job.Image)

	bctx, cancel := context.WithCancel(ctx)
	defer cancel()
	log := &logStream{b: b, id: job.ID, cancel: cancel, every: b.LogEvery, done: make(chan struct{}), stopped: make(chan struct{})}
	go log.run(bctx)
	digest, berr := b.build(bctx, job, log)
	if berr != nil && !log.isCancelled() {
		log.printf("Build failed: %v", berr)
	}
	log.stop(context.WithoutCancel(ctx))

	switch {
	case log.isCancelled():
		b.logf("build %d: cancelled", job.ID)
		return true, nil
	case ctx.Err() != nil:
		// kaji build is stopping: say so, or the deployment stays building.
		berr = errors.New("kaji build stopped before the build finished")
		ctx = context.WithoutCancel(ctx)
	}
	res := nodeapi.BuildResult{Digest: digest}
	if berr != nil {
		res = nodeapi.BuildResult{Error: truncate(berr.Error(), nodeapi.MaxErrorBytes)}
		b.logf("build %d: failed: %s", job.ID, res.Error)
	} else {
		b.logf("build %d: pushed %s@%s", job.ID, job.Image, digest)
	}
	return true, b.finish(ctx, job.ID, res)
}

// build checks out the job's source, runs its plan and returns the pushed
// image's digest.
func (b *Builder) build(ctx context.Context, job nodeapi.BuildJob, log *logStream) (string, error) {
	work, err := os.MkdirTemp(b.WorkDir, "kaji-build-"+strconv.FormatInt(job.ID, 10)+"-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(work)
	src := filepath.Join(work, "src")

	log.printf("Fetching %s at %s", job.Repo, job.Commit)
	if err := b.source(ctx, job.ID, src); err != nil {
		return "", err
	}
	cmds, err := Plan(src, job)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(work, "plan"), 0o755); err != nil {
		return "", err
	}
	for _, c := range cmds {
		log.printf("$ %s", c)
		if err := b.run(ctx, work, c, log); err != nil {
			return "", err
		}
	}
	return readDigest(metadataPath(work))
}

// run runs c in its own process group, so a cancel kills everything it
// started.
func (b *Builder) run(ctx context.Context, dir string, c Cmd, out io.Writer) error {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Dir = dir
	cmd.Env = b.env()
	cmd.Stdout = out
	cmd.Stderr = out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%s %s: %w", c.Name, firstArg(c), err)
	}
	return nil
}

func firstArg(c Cmd) string {
	if len(c.Args) == 0 {
		return ""
	}
	return c.Args[0]
}

func (b *Builder) env() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, tokenEnv+"=") {
			env = append(env, kv)
		}
	}
	return append(env, b.Env...)
}

// readDigest reads the pushed image's digest from buildctl's metadata file.
func readDigest(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("buildctl wrote no metadata: %w", err)
	}
	var md map[string]any
	if err := json.Unmarshal(raw, &md); err != nil {
		return "", fmt.Errorf("buildctl metadata: %w", err)
	}
	d, _ := md["containerimage.digest"].(string)
	if !strings.HasPrefix(d, "sha256:") {
		return "", errors.New("buildctl metadata has no containerimage.digest")
	}
	return d, nil
}

// --- Meridian ---------------------------------------------------------------

func (b *Builder) request(ctx context.Context, method, path string, body []byte, contentType string) (*http.Response, error) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(b.URL, "/")+path, r)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+b.Token)
	req.Header.Set("User-Agent", "kaji-build/"+Version)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	client := b.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	return resp, nil
}

// call sends one bounded request and drains the answer.
func (b *Builder) call(ctx context.Context, method, path string, body []byte, contentType string, into any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	resp, err := b.request(ctx, method, path, body, contentType)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if into != nil && resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(into); err != nil {
			return resp.StatusCode, fmt.Errorf("%s %s: decode: %w", method, path, err)
		}
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, nil
}

func (b *Builder) claim(ctx context.Context) (nodeapi.BuildJob, bool, error) {
	var job nodeapi.BuildJob
	status, err := b.call(ctx, http.MethodPost, "/agent/builds/claim", nil, "", &job)
	switch {
	case err != nil:
		return job, false, err
	case status == http.StatusNoContent:
		return job, false, nil
	case status != http.StatusOK:
		return job, false, fmt.Errorf("POST /agent/builds/claim: status %d", status)
	case job.ID == 0 || job.Image == "":
		return job, false, errors.New("POST /agent/builds/claim: a job without an id or image")
	}
	return job, true, nil
}

func (b *Builder) source(ctx context.Context, id int64, dir string) error {
	ctx, cancel := context.WithTimeout(ctx, sourceTimeout)
	defer cancel()
	path := fmt.Sprintf("/agent/builds/%d/source", id)
	resp, err := b.request(ctx, http.MethodGet, path, nil, "")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GET %s: status %d", path, resp.StatusCode)
	}
	return Untar(resp.Body, dir)
}

// errCancelled is Meridian answering 409 to a log post: the deployment was
// cancelled.
var errCancelled = errors.New("build cancelled")

func (b *Builder) postLog(ctx context.Context, id int64, text []byte) error {
	path := fmt.Sprintf("/agent/builds/%d/log", id)
	status, err := b.call(ctx, http.MethodPost, path, text, "text/plain; charset=utf-8", nil)
	switch {
	case err != nil:
		return err
	case status == http.StatusConflict:
		return errCancelled
	case status < 200 || status > 299:
		return fmt.Errorf("POST %s: status %d", path, status)
	}
	return nil
}

// finish reports how the build ended, trying a few times: a build Meridian
// never hears the end of stays building.
func (b *Builder) finish(ctx context.Context, id int64, res nodeapi.BuildResult) error {
	body, err := json.Marshal(res)
	if err != nil {
		return err
	}
	path := fmt.Sprintf("/agent/builds/%d/finish", id)
	for attempt := 1; ; attempt++ {
		status, err := b.call(ctx, http.MethodPost, path, body, "application/json", nil)
		switch {
		case err == nil && status == http.StatusConflict:
			b.logf("build %d: cancelled before it finished", id)
			return nil
		case err == nil && status >= 200 && status <= 299:
			return nil
		case err == nil:
			err = fmt.Errorf("POST %s: status %d", path, status)
		}
		if attempt == finishAttempts || status >= 400 && status < 500 {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(finishBackoff):
		}
	}
}

// --- the build log ----------------------------------------------------------

// logStream collects a build's output and sends it to Meridian every
// LogEvery, empty or not: each post is also how a build learns it was
// cancelled.
type logStream struct {
	b      *Builder
	id     int64
	cancel context.CancelFunc
	every  time.Duration

	mu        sync.Mutex
	buf       []byte
	cancelled bool
	failing   bool // the last post failed; said once in kaji build's log

	done, stopped chan struct{}
}

func (l *logStream) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	if over := len(l.buf) - maxPending; over > 0 {
		l.buf = l.buf[over:]
	}
	return len(p), nil
}

func (l *logStream) printf(format string, args ...any) {
	fmt.Fprintf(l, format+"\n", args...)
}

func (l *logStream) isCancelled() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cancelled
}

func (l *logStream) run(ctx context.Context) {
	defer close(l.stopped)
	every := l.every
	if every <= 0 {
		every = defaultLogEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-l.done:
			return
		case <-ctx.Done():
			return
		case <-t.C:
			l.flush(ctx)
		}
	}
}

// stop ends the ticker and sends what is left.
func (l *logStream) stop(ctx context.Context) {
	close(l.done)
	<-l.stopped
	if !l.isCancelled() {
		l.flush(ctx)
	}
}

// flush sends the pending text in posts of at most MaxLogPost, or one empty
// post when there is none. A 409 cancels the build; a failure keeps the
// rest for the next flush.
func (l *logStream) flush(ctx context.Context) {
	l.mu.Lock()
	pending := l.buf
	l.buf = nil
	l.mu.Unlock()

	for first := true; first || len(pending) > 0; first = false {
		n := min(len(pending), MaxLogPost)
		err := l.b.postLog(ctx, l.id, pending[:n])
		if errors.Is(err, errCancelled) {
			l.mu.Lock()
			l.cancelled = true
			l.mu.Unlock()
			l.cancel()
			return
		}
		if err != nil {
			l.mu.Lock()
			if !l.failing {
				l.b.logf("build %d: log: %v", l.id, err)
			}
			l.failing = true
			l.buf = append(pending, l.buf...)
			if over := len(l.buf) - maxPending; over > 0 {
				l.buf = l.buf[over:]
			}
			l.mu.Unlock()
			return
		}
		l.mu.Lock()
		l.failing = false
		l.mu.Unlock()
		pending = pending[n:]
	}
}

// truncate cuts s to at most limit bytes without splitting a rune.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	i := limit
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i]
}
