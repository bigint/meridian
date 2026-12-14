package model

import "github.com/bigint/meridian/server/auth"

// User: `display_name` is the name, or the email address when they have none.
type User struct {
	Name         *string   `json:"name"`
	EmailAddress string    `json:"email_address"`
	DisplayName  string    `json:"display_name"`
	Role         auth.Role `json:"role"`
}

type SessionInfo struct {
	User    User   `json:"user"`
	Version string `json:"version"`
}

// SignInRequest carries a password, a secret: never log it. A missing key reads as blank.
type SignInRequest struct {
	EmailAddress string `json:"email_address"`
	Password     string `json:"password"`
}

type FirstRunState struct {
	Open bool `json:"open"`
	// The server's version, such as 0.9.2, or dev.
	Version string `json:"version"`
}
