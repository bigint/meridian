package model

import (
	"time"

	"github.com/bigint/meridian/server/deploy"
	"github.com/bigint/meridian/server/service"
	"github.com/google/uuid"
)

type Project struct {
	ID       uuid.UUID        `json:"id"`
	Name     string           `json:"name"`
	Services []ProjectService `json:"services"`
	// Of any service and status; absent when none.
	LastDeploy *LastDeploy `json:"last_deploy,omitzero"`
}

// ProjectService is a service as the projects list shows it.
type ProjectService struct {
	ID     uuid.UUID      `json:"id"`
	Name   string         `json:"name"`
	Source service.Source `json:"source"`
	// The newest deployment's status; null before the first.
	Status *deploy.Status `json:"status"`
}

type LastDeploy struct {
	ID          uuid.UUID     `json:"id"`
	ServiceName string        `json:"service_name"`
	Status      deploy.Status `json:"status"`
	CreatedAt   time.Time     `json:"created_at"`
}

type ProjectList struct {
	Projects []Project `json:"projects"`
}

// ProjectInput: a missing name reads as blank, which the handler refuses.
type ProjectInput struct {
	Name string `json:"name"`
}

type ProjectDetail struct {
	ID        uuid.UUID        `json:"id"`
	Name      string           `json:"name"`
	CreatedAt time.Time        `json:"created_at"`
	Services  []ServiceSummary `json:"services"`
}

// ServiceLink is one service of a project reaching another at its private name.
type ServiceLink struct {
	// The service whose variables name the other.
	From uuid.UUID `json:"from"`
	// The service they name.
	To uuid.UUID `json:"to"`
}

type ProjectLinks struct {
	Links []ServiceLink `json:"links"`
}

// ProjectLayoutInput is where cards sit on a project's canvas. Services left out keep theirs.
type ProjectLayoutInput struct {
	Positions []servicePosition `json:"positions"`
}

// servicePosition is where one service's card sits.
type servicePosition struct {
	ServiceID uuid.UUID `json:"service_id"`
	X         int32     `json:"x"`
	Y         int32     `json:"y"`
}
