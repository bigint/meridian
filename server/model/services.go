package model

import (
	"time"

	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/service"
	"github.com/google/uuid"
)

type ServiceSummary struct {
	ID     uuid.UUID      `json:"id"`
	Name   string         `json:"name"`
	Source service.Source `json:"source"`
	// The newest deployment's status; null before the first
	Status *deploy.Status `json:"status"`
	// The first domain added.
	Domain *string `json:"domain"`
	// Its volume, if it has one; with one it runs on one node.
	Volume *VolumeSummary `json:"volume"`
	// Where its card sits on the project's canvas; null until someone moves it.
	Position *Position `json:"position"`
	// Changes staged for its next deploy, as ServiceDetail counts them.
	Staged int `json:"staged"`
}

// Position is a point on a project's canvas, in pixels.
type Position struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
}

type VolumeSummary struct {
	Path string `json:"path"`
	// What it holds, as last measured; null before the first measurement.
	UsedBytes *int64 `json:"used_bytes"`
}

type VolumeDetail struct {
	Path string `json:"path"`
	// The node that holds its data; null before the first deploy.
	Node *NamedRef `json:"node"`
	// What it holds, as last measured; null before the first measurement.
	UsedBytes  *int64     `json:"used_bytes"`
	MeasuredAt *time.Time `json:"measured_at"`
}

// ServiceInput makes a service; it may carry a registry password, a secret: never log it.
type ServiceInput struct {
	Name   string         `json:"name"`
	Source service.Source `json:"source"`
	// Meridian sets PORT to it; 8080 when left out.
	Port *int64 `json:"port" ts:"nullable"`
	// For an image from a private registry, what it takes to pull it.
	Registry *RegistryCredentials `json:"registry" ts:"nullable"`
}

// RegistryCredentials carries a password, a secret: never log it.
type RegistryCredentials struct {
	Username string `json:"username"`
	// Or a token, such as a GitHub token that can read packages for GHCR.
	Password string `json:"password"`
}

// RegistrySignIn is used only for an image on this registry; the password is never answered.
type RegistrySignIn struct {
	// Its host, and port, in lower case; Docker Hub is `docker.io`.
	Registry string `json:"registry"`
	Username string `json:"username"`
}

type ServiceDetail struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Project NamedRef  `json:"project"`
	// How many variables it has. Their values are never part of this answer.
	VariablesCount int64             `json:"variables_count"`
	Settings       service.Settings  `json:"settings"`
	Draft          *service.Settings `json:"draft"`
	// Draft settings changed, plus one for staged nodes, plus one for changed variables.
	PendingChanges int `json:"pending_changes"`
	// Variables changed since the newest deployment; counts as a pending change.
	VariablesChanged bool        `json:"variables_changed"`
	Active           *Deployment `json:"active"`
	AutoDeployPaused bool        `json:"auto_deploy_paused"`
	// In the order they were added.
	Domains []string `json:"domains"`
	// The credentials its image is pulled with from a private registry.
	Registry *RegistrySignIn `json:"registry"`
	// One by default, picked on the first deploy; none before then. The user's last applied pick,
	// though its deployment hasn't gone live.
	NodeIDs []uuid.UUID `json:"node_ids"`
	// Take over `node_ids` on the next apply; null when none are staged.
	DraftNodeIDs *[]uuid.UUID `json:"draft_node_ids"`
	// Live nodes its current deployment runs on; with a volume only the first.
	Nodes  []NamedRef    `json:"nodes"`
	Volume *VolumeDetail `json:"volume"`
}

type ServiceNodesInput struct {
	// Live nodes: at least one, and only one for a service with a volume.
	NodeIDs []uuid.UUID `json:"node_ids"`
}

type ServiceProjectInput struct {
	// The project to move it to.
	ProjectID uuid.UUID `json:"project_id"`
}

type VolumeInput struct {
	Path string `json:"path"`
	// The node that keeps it, for a service that runs on more than one.
	NodeID *uuid.UUID `json:"node_id" ts:"optional"`
}

type DraftInput struct {
	Settings service.Settings `json:"settings"`
}

// Variables are a service's variables; their values are secrets: never log them.
type Variables struct {
	Vars StringMap `json:"vars"`
	// New with every change. A save sends back the one it read, and is refused if they changed since.
	Version string `json:"version"`
}

type DomainInput struct {
	// Such as shop.example.com.
	Name string `json:"name"`
}
