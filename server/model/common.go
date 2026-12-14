package model

import "github.com/google/uuid"

type NamedRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type Created struct {
	ID uuid.UUID `json:"id"`
}

// StringMap is labels, filters and variables; httpapi.WriteJSON writes the keys sorted.
type StringMap map[string]string
