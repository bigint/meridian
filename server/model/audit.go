package model

import (
	"time"

	"github.com/google/uuid"
)

type AuditRow struct {
	ID         uuid.UUID  `json:"id"`
	At         time.Time  `json:"at"`
	Actor      string     `json:"actor"`
	Action     string     `json:"action"`
	TargetKind *string    `json:"target_kind"`
	TargetID   *uuid.UUID `json:"target_id"`
	// The target's name now: a service's or server's name, a user's display name, a deployment's
	// service. Nil once it is gone.
	TargetName *string    `json:"target_name"`
	ProjectID  *uuid.UUID `json:"project_id"`
	// Nil once the project is deleted.
	ProjectName *string `json:"project_name"`
	// The commit of the deployment the row made or acted on.
	CommitSHA     *string `json:"commit_sha"`
	CommitMessage *string `json:"commit_message"`
	Details       any     `json:"details"`
}

// AuditPage is 50 rows, newest first; Next is the `before` of the page after this one.
type AuditPage struct {
	Rows []AuditRow `json:"rows"`
	Next *uuid.UUID `json:"next"`
}

// AuditKind is a group of actions to filter by.
type AuditKind string

const (
	AuditKindDeploys  AuditKind = "deploys"
	AuditKindServices AuditKind = "services"
	AuditKindPeople   AuditKind = "people"
	auditKindSettings AuditKind = "settings"
)

func (k *AuditKind) UnmarshalText(text []byte) error {
	return setWord(k, text, "audit kind", AuditKindDeploys, AuditKindServices, AuditKindPeople, auditKindSettings)
}

// ListAuditParams is the audit list's query string.
type ListAuditParams struct {
	User    *uuid.UUID
	Project *uuid.UUID
	Kind    *AuditKind
	Before  *uuid.UUID
}
