package proto

// Builder protocol: an empty log post is a heartbeat, 409 means stop, and a repeated finish gets 200.

import (
	"fmt"
	"time"

	"github.com/google/uuid"
)

const ClaimPath = "/agent/builds/claim"

// BuildsPath holds a build's own paths, under `{BuildsPath}/{id}`.
const BuildsPath = "/agent/builds"

func SourcePath(id uuid.UUID) string {
	return fmt.Sprintf("%s/%s/source", BuildsPath, id)
}

func LogPath(id uuid.UUID) string {
	return fmt.Sprintf("%s/%s/log", BuildsPath, id)
}

func FinishPath(id uuid.UUID) string {
	return fmt.Sprintf("%s/%s/finish", BuildsPath, id)
}

const (
	PrunePath  = "/agent/builds/prune"
	PrunedPath = "/agent/builds/pruned"
)

const (
	LogContentType    = "text/plain; charset=utf-8"
	SourceContentType = "application/gzip"
)

const (
	MaxLogPost       = 64 << 10
	MaxBuildLogBytes = 1 << 20
	MaxFinishBytes   = 64 << 10
)

// BuilderQuietAfter: a builder posts every second, so this much quiet means it died; it also
// bounds finish retries.
const BuilderQuietAfter = 10 * time.Minute

const (
	CommitSHAArg    = "MERIDIAN_GIT_COMMIT_SHA"
	DeploymentIDArg = "MERIDIAN_DEPLOYMENT_ID"
)

// PerDeploymentArgs are kept out of the cache key of steps that mount variables as secrets, or no
// build would reuse one.
var PerDeploymentArgs = []string{CommitSHAArg, DeploymentIDArg}

// MaxPruneBatch: a full batch means there may be more.
const MaxPruneBatch = 100

const (
	MaxPruneRepositories = 10_000
	MaxPruneBytes        = 1 << 20
)

// ClaimRequest names the builds the builder is still running: any other it holds is let go.
type ClaimRequest struct {
	Running []uuid.UUID `json:"running"`
}

type BuildJob struct {
	ID uuid.UUID `json:"id"`
	// Railpack's cache key, so no two services share a cache mount.
	Service uuid.UUID `json:"service"`
	Repo    string    `json:"repo"`
	Commit  string    `json:"commit"`
	RootDir *string   `json:"root_dir,omitzero"`
	// Relative to RootDir; none uses its `Dockerfile` if any, else Railpack.
	DockerfilePath *string `json:"dockerfile_path,omitzero"`
	BuildCommand   *string `json:"build_command,omitzero"`
	StartCommand   *string `json:"start_command,omitzero"`
	// The builder pushes on loopback; nodes pull from its private address.
	Image string `json:"image"`
	// Railpack sees all; a Dockerfile sees those it declares with `ARG`, any as a secret.
	BuildArgs map[string]string `json:"build_args,omitempty"`
}

// String hides the build args' values, which may be secret.
func (j BuildJob) String() string {
	// plain has no String method, so Sprintf prints its fields.
	type plain BuildJob
	j.BuildArgs = redactValues(j.BuildArgs)
	return fmt.Sprintf("%+v", plain(j))
}

// BuildResult is how a build ended: exactly one of Pushed and Failed is set.
type BuildResult struct {
	Pushed *BuildPushed `json:"pushed,omitzero"`
	Failed *BuildFailed `json:"failed,omitzero"`
}

type BuildPushed struct {
	Digest string `json:"digest"`
}

type BuildFailed struct {
	Error string `json:"error"`
}

func BuildResultPushed(digest string) BuildResult {
	return BuildResult{Pushed: &BuildPushed{Digest: digest}}
}

func BuildResultFailed(err string) BuildResult {
	return BuildResult{Failed: &BuildFailed{Error: err}}
}

type PruneRequest struct {
	Repositories []string `json:"repositories"`
}

type PruneList struct {
	Images           []PruneImage `json:"images"`
	DeadRepositories []string     `json:"dead_repositories,omitempty"`
}

// PruneImage is deleted by tag, not manifest, so another deployment's tag on the same digest
// survives.
type PruneImage struct {
	Deployment uuid.UUID `json:"deployment"`
	Repository string    `json:"repository"`
	Tag        string    `json:"tag"`
}

type Pruned struct {
	Deployments []uuid.UUID `json:"deployments"`
}
