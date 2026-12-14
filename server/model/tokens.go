package model

import "time"

// JoinRole is what a join token lets a new server be.
type JoinRole string

const (
	JoinRoleBuilder JoinRole = "builder"
	JoinRoleNode    JoinRole = "node"
)

func (r *JoinRole) UnmarshalText(text []byte) error {
	return setWord(r, text, "join role", JoinRoleBuilder, JoinRoleNode)
}

// JoinTokenInput is a builder, a node or both; the control server is set up with install.sh control.
type JoinTokenInput struct {
	Roles []JoinRole `json:"roles"`
}

// JoinTokenCreated is shown once: its command carries the token, a secret: never log it.
type JoinTokenCreated struct {
	Command   string    `json:"command"`
	ExpiresAt time.Time `json:"expires_at"`
}
