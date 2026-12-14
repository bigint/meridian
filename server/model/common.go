package model

import "github.com/google/uuid"

// NamedRef is a row by its id and name.
type NamedRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// Created is the id of what a request made.
type Created struct {
	ID uuid.UUID `json:"id"`
}

// StringMap is labels, filters, variables: string keys to string values. httpapi.WriteJSON writes
// the keys sorted.
type StringMap map[string]string
