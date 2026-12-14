package model

import (
	"encoding/json/v2"

	"github.com/google/uuid"
)

// NamedRef is a row by its id and name.
type NamedRef struct {
	ID   uuid.UUID `json:"id" db:"id"`
	Name string    `json:"name" db:"name"`
}

// Created is the id of what a request made.
type Created struct {
	ID uuid.UUID `json:"id"`
}

// StringMap is labels, filters, variables: string keys to string values, sorted.
type StringMap map[string]string

// MarshalJSON writes the keys sorted, so the same map is always the same JSON.
func (m StringMap) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]string(m), json.Deterministic(true))
}
