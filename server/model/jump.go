package model

import "github.com/google/uuid"

type JumpKind string

const (
	JumpKindService JumpKind = "service"
	JumpKindServer  JumpKind = "server"
	JumpKindProject JumpKind = "project"
)

type JumpResult struct {
	Kind JumpKind  `json:"kind"`
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// JumpResults is up to eight, best first.
type JumpResults struct {
	Results []JumpResult `json:"results"`
}
