// Package form holds what a request got wrong, field by field.
package form

import (
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"
)

// FieldErrors is each field's messages. The zero value is empty and ready to use. It writes as a
// JSON object sorted by field, so the body is stable.
type FieldErrors map[string][]string

// Invalid is one message for one field.
func Invalid(field string, message string) FieldErrors {
	return FieldErrors{field: {message}}
}

// Add adds one message to a field.
func (e *FieldErrors) Add(field string, message string) {
	if *e == nil {
		*e = FieldErrors{}
	}
	(*e)[field] = append((*e)[field], message)
}

// Err is nil when no field has a message, else the errors themselves.
func (e FieldErrors) Err() error {
	if len(e) == 0 {
		return nil
	}
	return e
}

func (e FieldErrors) Error() string {
	var out strings.Builder
	out.WriteString("validation failed: ")
	first := true
	for _, field := range slices.Sorted(maps.Keys(e)) {
		for _, message := range e[field] {
			if !first {
				out.WriteString("; ")
			}
			first = false
			out.WriteString(field)
			out.WriteString(" ")
			out.WriteString(message)
		}
	}
	return out.String()
}

// MarshalJSON writes the fields sorted by name.
func (e FieldErrors) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string][]string(e), json.Deterministic(true))
}
