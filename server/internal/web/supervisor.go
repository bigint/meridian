// Package web runs the Next.js server as a child of the Go server and hands
// it every request that isn't for the API.
package web

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"time"

	"github.com/bigint/meridian/server/internal/config"
)

// Addr is where the Next.js server listens.
const Addr = "127.0.0.1:3001"

const (
	probeInterval = 250 * time.Millisecond
	reprobeEvery  = 5 * time.Second
	missesAllowed = 2 // a third failed probe in a row makes a ready child not ready
	probeTimeout  = 2 * time.Second
	stopTimeout   = 10 * time.Second
	firstBackoff  = time.Second
	maxBackoff    = 30 * time.Second
	childPath     = "/usr/local/bin:/usr/bin:/bin"
)

// Supervisor runs the Next.js server, restarts it when it dies, and reports
// whether it answers.
type Supervisor struct {
	Command []string // argv of the child; nil means something else runs it
	Env     []string // its whole environment
	Token   string   // the internal token, the first line of the child's stdin
	Dir     string
	Probe   string        // URL polled every 250 ms until it answers 200
	Reprobe time.Duration // how often a ready child is probed again; 0 means 5 s
	Log     *slog.Logger

	ready    atomic.Bool
	childPID atomic.Int64
}

// Ready reports whether the Next.js server has answered its probe since it
// last started, and hasn't since failed three probes in a row.
func (s *Supervisor) Ready() bool { return s.ready.Load() }

func (s *Supervisor) pid() int { return int(s.childPID.Load()) }

func (s *Supervisor) log() *slog.Logger {
	if s.Log == nil {
		return slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	return s.Log
}

// Run starts the child and restarts it when it exits, waiting 1 second and
// doubling up to 30 seconds between attempts; a child that became ready
// resets the wait. When ctx ends, Run stops the child and returns. With no
// Command it only polls the probe, so Ready reports what the probe says.
func (s *Supervisor) Run(ctx context.Context) error {
	defer s.ready.Store(false)
	if len(s.Command) == 0 {
		s.watch(ctx)
		return nil
	}
	backoff := firstBackoff
	for {
		wasReady, err := s.runOnce(ctx)
		if ctx.Err() != nil {
			return err
		}
		if wasReady {
			backoff = firstBackoff
		}
		s.log().Error("web server exited; restarting", "error", err, "in", backoff)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// runOnce runs the child until it exits or ctx ends. It reports whether the
// child became ready. Its error is the child's exit, or a failure to stop it.
func (s *Supervisor) runOnce(ctx context.Context) (bool, error) {
	cmd := exec.Command(s.Command[0], s.Command[1:]...)
	cmd.Env = s.Env
	cmd.Dir = s.Dir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// The child reads the internal token from the first line of this pipe,
	// so the token is in no command line or environment another user could
	// read. Then it exits when the pipe closes: on Stop, or when we die.
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return false, fmt.Errorf("web server stdin: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return false, fmt.Errorf("start web server: %w", err)
	}
	s.childPID.Store(int64(cmd.Process.Pid))
	// One short line fits the pipe's buffer, so this doesn't wait on the
	// child. If the child has already died, its exit says why.
	if _, err := io.WriteString(stdin, s.Token+"\n"); err != nil {
		s.log().Warn("write the web server's token", "error", err)
	}

	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()

	var becameReady atomic.Bool
	probeCtx, stopProbe := context.WithCancel(ctx)
	probed := make(chan struct{})
	go func() {
		defer close(probed)
		s.monitor(probeCtx, &becameReady)
	}()
	defer func() {
		stopProbe()
		<-probed
		s.ready.Store(false)
	}()

	select {
	case err := <-exited:
		return becameReady.Load(), fmt.Errorf("web server exited: %w", errOrClean(err))
	case <-ctx.Done():
	}

	// Closing stdin is the only stop signal: a child run through sudo belongs
	// to another user, so no signal of ours reaches it.
	stdin.Close()
	select {
	case <-exited:
		return becameReady.Load(), nil
	case <-time.After(stopTimeout):
	}
	// The backstop works only when the child is ours to signal.
	_ = cmd.Process.Kill()
	select {
	case <-exited:
	case <-time.After(time.Second):
	}
	return becameReady.Load(), fmt.Errorf("web server didn't stop within %s of closing its stdin", stopTimeout)
}

func errOrClean(err error) error {
	if err == nil {
		return errors.New("status 0")
	}
	return err
}

// monitor polls the probe until it answers 200, then marks s ready and sets
// becameReady. From then on it probes every Reprobe until ctx ends: three
// failures in a row make s not ready, and the next success makes it ready
// again. The child isn't restarted for this: it may belong to another user,
// so no signal of ours reaches it, and a child that exits is restarted anyway.
func (s *Supervisor) monitor(ctx context.Context, becameReady *atomic.Bool) {
	t := time.NewTicker(probeInterval)
	defer t.Stop()
	for !s.probe(ctx) {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
	s.ready.Store(true)
	becameReady.Store(true)
	s.log().Info("web server is ready")

	every := s.Reprobe
	if every <= 0 {
		every = reprobeEvery
	}
	t.Reset(every)
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if s.probe(ctx) {
			if misses > missesAllowed {
				s.ready.Store(true)
				s.log().Info("web server answers its probe again")
			}
			misses = 0
			continue
		}
		if ctx.Err() != nil {
			return
		}
		misses++
		if misses == missesAllowed+1 {
			s.ready.Store(false)
			s.log().Warn("web server stopped answering its probe", "failures", misses)
		}
	}
}

// watch polls the probe until ctx ends, keeping Ready equal to its answer.
func (s *Supervisor) watch(ctx context.Context) {
	t := time.NewTicker(probeInterval)
	defer t.Stop()
	for {
		s.ready.Store(s.probe(ctx))
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

var probeClient = &http.Client{Timeout: probeTimeout}

func (s *Supervisor) probe(ctx context.Context) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Probe, nil)
	if err != nil {
		return false
	}
	res, err := probeClient.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	io.Copy(io.Discard, res.Body)
	return res.StatusCode == http.StatusOK
}

// Command is the argv and the whole environment of the Next.js server for
// cfg. argv is nil when cfg.WebDir is empty: in development something else
// runs Next.js on Addr. The environment carries nothing from ours, so the
// child never sees SECRET_KEY_BASE or any other secret. Neither carries the
// internal token: the Supervisor writes it to the child's stdin, because
// sudo's argv is readable by every user in /proc.
func Command(cfg config.Config) (argv, env []string) {
	if cfg.WebDir == "" {
		return nil, nil
	}
	host, port, _ := net.SplitHostPort(Addr)
	env = []string{
		"NODE_ENV=production",
		"PORT=" + port,
		"HOSTNAME=" + host,
		"MERIDIAN_API_URL=http://127.0.0.1:" + cfg.Port,
		"MERIDIAN_VERSION=" + cfg.Version,
		"PATH=" + childPath,
	}
	// An absolute path, so the one process can be found by its command line.
	script := filepath.Join(cfg.WebDir, "start.mjs")
	if cfg.WebUser != "" {
		argv = []string{"/usr/bin/sudo", "--non-interactive", "--user=" + cfg.WebUser, "/usr/bin/env", "--ignore-environment"}
		argv = append(argv, env...)
		return append(argv, "node", script), env
	}
	// The child's PATH may not cover where node is installed here, so find it
	// on ours.
	node, err := exec.LookPath("node")
	if err != nil {
		node = "node"
	}
	return []string{node, script}, env
}
