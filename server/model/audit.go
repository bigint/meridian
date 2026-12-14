package model

import (
	"time"

	"github.com/google/uuid"
)

type AuditRow struct {
	ID         uuid.UUID  `json:"id" db:"id"`
	At         time.Time  `json:"at" db:"at"`
	Actor      string     `json:"actor" db:"actor"`
	UserID     *uuid.UUID `json:"user_id" db:"user_id"`
	Action     string     `json:"action" db:"action"`
	TargetKind *string    `json:"target_kind" db:"target_kind"`
	TargetID   *uuid.UUID `json:"target_id" db:"target_id"`
	// The target's name now: a service's or server's name, a user's display name, a deployment's
	// service. Nil once it is gone.
	TargetName *string    `json:"target_name" db:"target_name"`
	ProjectID  *uuid.UUID `json:"project_id" db:"project_id"`
	// Nil once the project is deleted.
	ProjectName *string `json:"project_name" db:"project_name"`
	// The commit of the deployment the row made or acted on.
	CommitSHA     *string `json:"commit_sha" db:"commit_sha"`
	CommitMessage *string `json:"commit_message" db:"commit_message"`
	Details       any     `json:"details" db:"details"`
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

type ListAuditParams struct {
	User    *uuid.UUID `json:"user" ts:"nullable"`
	Project *uuid.UUID `json:"project" ts:"nullable"`
	Kind    *AuditKind `json:"kind" ts:"nullable"`
	Before  *uuid.UUID `json:"before" ts:"nullable"`
}
