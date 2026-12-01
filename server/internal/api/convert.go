package api

import (
	"database/sql"
	"time"

	"github.com/bigint/meridian/server/internal/store"
)

// labels copies a server's labels into the API's type.
func labels(m store.StringMap) StringMap {
	out := StringMap{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

// nonNil is s, or an empty slice for nil, so JSON says [] and never null.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// optional is s, or nil when it is empty.
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// nullInt is the number, or nil for NULL.
func nullInt(n sql.NullInt64) *int64 {
	if !n.Valid {
		return nil
	}
	return &n.Int64
}

// orZero is *p, or the zero value when p is nil.
func orZero[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// nullString is the string, or nil for NULL.
func nullString(s sql.NullString) *string {
	if !s.Valid {
		return nil
	}
	return &s.String
}

// nullTime is the time in UTC, or nil for NULL.
func nullTime(t store.NullTime) *time.Time {
	if !t.Valid {
		return nil
	}
	u := t.Time.UTC()
	return &u
}
