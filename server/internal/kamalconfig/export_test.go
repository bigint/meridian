package kamalconfig

import (
	"testing"
	"time"
)

// Command is the unexported command builder, for the tests: the environment
// the process starts with, and its argv, for a parse whose HOME is home.
func Command(r *Runner, home string) (env, argv []string) { return r.command(home) }

// MakeHome is the unexported maker of a parse's directory.
func MakeHome(r *Runner) (string, error) { return r.makeHome() }

// StandInForSudo runs path instead of sudo, and waits at most wait for each
// step of a sweep, until the test ends.
func StandInForSudo(t *testing.T, path string, wait time.Duration) {
	oldSudo, oldWait := sudo, sweepTimeout
	sudo, sweepTimeout = path, wait
	t.Cleanup(func() { sudo, sweepTimeout = oldSudo, oldWait })
}
