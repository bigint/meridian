package deploy

import (
	"errors"
	"fmt"
	"strings"
)

// Kind is why a deployment was made.
type Kind string

const (
	// KindPush is a new commit on the branch.
	KindPush Kind = "push"
	// KindManual is made, applied, deployed the newest commit, or resumed auto-deploy.
	KindManual   Kind = "manual"
	KindRollback Kind = "rollback"
	// KindRedeploy is deployed again as set, or a retried build.
	KindRedeploy Kind = "redeploy"
)

func (k Kind) String() string {
	return string(k)
}

// Status is where a deployment is.
type Status string

const (
	// StatusQueued is waiting for a builder.
	StatusQueued   Status = "queued"
	StatusBuilding Status = "building"
	// StatusDeploying has an image; its nodes are starting it.
	StatusDeploying Status = "deploying"
	StatusActive    Status = "active"
	StatusFailed    Status = "failed"
	// StatusCancelled is cancelled, or a newer one went out first: it never ran.
	StatusCancelled Status = "cancelled"
	// StatusRemoved went live, then a newer deployment replaced it.
	StatusRemoved Status = "removed"
)

// Statuses is every status, in a deployment's order.
var Statuses = [7]Status{
	StatusQueued,
	StatusBuilding,
	StatusDeploying,
	StatusActive,
	StatusFailed,
	StatusCancelled,
	StatusRemoved,
}

// ParseStatus is the status named word, false for none.
func ParseStatus(word string) (Status, bool) {
	for _, status := range Statuses {
		if string(status) == word {
			return status, true
		}
	}
	return "", false
}

func (s Status) String() string {
	return string(s)
}

// Callers match these with errors.Is. Any other error from this package is a store or variables
// error, wrapped as "deployments: …".
var (
	ErrNotFound       = errors.New("deployments: no such deployment or service")
	ErrNoImage        = errors.New("deployments: no image to roll back to")
	ErrNothingToApply = errors.New("deployments: nothing to apply")
	ErrNotCancellable = errors.New("deployments: not cancellable")
	ErrNotRetryable   = errors.New("deployments: not retryable")
	ErrNotRepository  = errors.New("deployments: not built from a repository")
	ErrNotImage       = errors.New("deployments: runs no image")
	ErrSourceChanged  = errors.New("deployments: the source changed")
)

// wrap marks a store or variables error as this package's.
func wrap(err error) error {
	return fmt.Errorf("deployments: %w", err)
}

// SkipCI is true when a commit message asks not to deploy.
func SkipCI(message string) bool {
	m := strings.ToLower(message)
	for _, tag := range []string{"[skip ci]", "[ci skip]", "[skip deploy]"} {
		if strings.Contains(m, tag) {
			return true
		}
	}
	return false
}

// firstLine is the message's first line, trimmed, unless it is empty.
func firstLine(message string) (string, bool) {
	if message == "" {
		return "", false
	}
	line, _, _ := strings.Cut(message, "\n")
	line = strings.TrimSuffix(line, "\r")
	line = strings.TrimSpace(line)
	if line == "" {
		return "", false
	}
	return line, true
}
