package main

// Steps run the repository's code, so they get only the environment they need, never the
// builder's token.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

// outputGrace: a process a step left behind can hold the output open.
const outputGrace = 5 * time.Second

// passedEnv is the builder's variables a step gets, with every one starting passedPrefix.
var passedEnv = []string{
	"PATH",
	"HOME",
	"TMPDIR",
	"DOCKER_CONFIG",
	"SSL_CERT_FILE",
	"SSL_CERT_DIR",
	"HTTP_PROXY",
	"HTTPS_PROXY",
	"NO_PROXY",
	"http_proxy",
	"https_proxy",
	"no_proxy",
}

const passedPrefix = "RAILPACK_"

// runStep runs step in dir, in a process group of its own, with its output in the log. A cancel
// kills the whole group.
func runStep(ctx context.Context, step *Step, dir, buildkitHost string, log *BuildLog) error {
	command := exec.CommandContext(ctx, step.Program, step.Args...)
	command.Dir = dir
	command.Env = stepEnv(step, buildkitHost)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	command.Cancel = func() error {
		return syscall.Kill(-command.Process.Pid, syscall.SIGKILL)
	}
	command.WaitDelay = outputGrace
	command.Stdout = log
	command.Stderr = log
	err := command.Run()
	if ctx.Err() != nil {
		return errCancelled
	}
	// The step succeeded; something it left behind still held its output after the grace.
	if errors.Is(err, exec.ErrWaitDelay) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", step.Name(), err)
	}
	return nil
}

// stepEnv is the environment a step gets: the passed variables, BUILDKIT_HOST and the step's own,
// later ones winning.
func stepEnv(step *Step, buildkitHost string) []string {
	var env []string
	for _, entry := range os.Environ() {
		name, _, _ := strings.Cut(entry, "=")
		if slices.Contains(passedEnv, name) || strings.HasPrefix(name, passedPrefix) {
			env = append(env, entry)
		}
	}
	env = append(env, "BUILDKIT_HOST="+buildkitHost)
	for _, variable := range step.Env {
		env = append(env, variable.Name+"="+variable.Value)
	}
	return env
}
