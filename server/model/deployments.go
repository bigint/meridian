package model

import (
	"time"

	"github.com/bigint/meridian/server/deploy"
	"github.com/google/uuid"
)

type Deployment struct {
	ID        uuid.UUID   `json:"id"`
	ServiceID uuid.UUID   `json:"service_id"`
	Kind      deploy.Kind `json:"kind"`
	CommitSHA *string     `json:"commit_sha"`
	// That commit's message's first line.
	CommitMessage *string `json:"commit_message"`
	// `owner/name`; null for an image deployment.
	Repo   *string `json:"repo"`
	Branch *string `json:"branch"`
	// Null until a build pushes one.
	Image *string `json:"image"`
	// It has one, and its builder's registry hasn't given it up.
	ImageAvailable bool          `json:"image_available"`
	Status         deploy.Status `json:"status"`
	Error          *string       `json:"error"`
	// Who asked for it; null for Meridian itself
	Actor *string `json:"actor"`
	// For their picture; null for Meridian itself
	ActorEmail *string    `json:"actor_email"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
}

// DeploymentList is the service's last 50, newest first.
type DeploymentList struct {
	Deployments []Deployment `json:"deployments"`
}

type BuildLog struct {
	Log string `json:"log"`
	// The log lost its start to the 1 MiB kept: log is the end of it.
	Truncated  bool       `json:"truncated"`
	Deployment Deployment `json:"deployment"`
	// How many days ClickHouse keeps logs.
	LogDays int64 `json:"log_days"`
}

type RecentDeployment struct {
	ID        uuid.UUID   `json:"id"`
	Kind      deploy.Kind `json:"kind"`
	CommitSHA *string     `json:"commit_sha"`
	// That commit's message's first line.
	CommitMessage *string `json:"commit_message"`
	// Null until a build pushes one.
	Image  *string       `json:"image"`
	Status deploy.Status `json:"status"`
	Error  *string       `json:"error"`
	// Who asked for it; null for Meridian itself
	Actor *string `json:"actor"`
	// For their picture; null for Meridian itself
	ActorEmail *string    `json:"actor_email"`
	CreatedAt  time.Time  `json:"created_at"`
	StartedAt  *time.Time `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at"`
	Service    NamedRef   `json:"service"`
	Project    NamedRef   `json:"project"`
}

type RecentDeploymentList struct {
	Deployments []RecentDeployment `json:"deployments"`
}

// listRecentDeploymentsParams is the recent deployments' query. A status that isn't one, or a negative limit, is a form error under its name; a limit that isn't a number is unreadable, and 0 means the default.
type listRecentDeploymentsParams struct {
	// Comma list of statuses
	Status string `json:"status" ts:"nullable"`
	Limit  *int64 `json:"limit" ts:"nullable"`
}
