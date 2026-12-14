package model

import (
	"time"

	"github.com/bigint/meridian/server/auth"
	"github.com/google/uuid"
)

type UserRow struct {
	ID           uuid.UUID  `json:"id" db:"id"`
	Name         *string    `json:"name" db:"name"`
	EmailAddress string     `json:"email_address" db:"email_address"`
	DisplayName  string     `json:"display_name" db:"display_name"`
	Role         auth.Role  `json:"role" db:"role"`
	LastSeenAt   *time.Time `json:"last_seen_at" db:"last_seen_at"`
	IsYou        bool       `json:"is_you" db:"is_you"`
}

// InviteRow is an invite that hasn't been used or expired; `created_by` is who made it.
type InviteRow struct {
	ID           uuid.UUID `json:"id" db:"id"`
	EmailAddress string    `json:"email_address" db:"email_address"`
	Role         auth.Role `json:"role" db:"role"`
	CreatedBy    *string   `json:"created_by" db:"created_by"`
	ExpiresAt    time.Time `json:"expires_at" db:"expires_at"`
}

type UserList struct {
	Users   []UserRow   `json:"users"`
	Invites []InviteRow `json:"invites"`
}

type InviteRequest struct {
	EmailAddress string    `json:"email_address"`
	Role         auth.Role `json:"role"`
}

type RoleRequest struct {
	Role auth.Role `json:"role"`
}

// LinkSent is an invite or reset link: `emailed` when it went out by email; `email_error` when an
// SMTP server is set but the email didn't go. The link signs someone in and is shown once: never log it.
type LinkSent struct {
	URL        string  `json:"url"`
	Emailed    bool    `json:"emailed"`
	EmailError *string `json:"email_error"`
}

// LinkInfo: `kind` is `invite` or `reset`.
type LinkInfo struct {
	Kind         string `json:"kind"`
	EmailAddress string `json:"email_address"`
}

// AcceptLinkRequest carries a password, a secret: never log it. `name` is ignored for a reset.
type AcceptLinkRequest struct {
	Name     string `json:"name"`
	Password string `json:"password"`
}
