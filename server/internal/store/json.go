package store

import (
	"bytes"
	"database/sql/driver"
	"encoding/json"
	"fmt"
)

// The JSON columns. Each scans JSON text (NULL scans as empty) and writes
// compact JSON text; an empty value writes its empty form ([] or {}), never
// null.

// Strings is a JSON array of strings: servers.roles and join_tokens.roles.
type Strings []string

// StringMap is a JSON object of strings: servers.labels.
type StringMap map[string]string

// Details is events.details.
type Details map[string]any

// Scan implements sql.Scanner.
func (s *Strings) Scan(src any) error { return scanJSON(src, (*[]string)(s)) }

// Value implements driver.Valuer.
func (s Strings) Value() (driver.Value, error) {
	if s == nil {
		s = Strings{}
	}
	return valueJSON(s)
}

// Scan implements sql.Scanner.
func (m *StringMap) Scan(src any) error { return scanJSON(src, (*map[string]string)(m)) }

// Value implements driver.Valuer.
func (m StringMap) Value() (driver.Value, error) {
	if m == nil {
		m = StringMap{}
	}
	return valueJSON(m)
}

// Scan implements sql.Scanner.
func (d *Details) Scan(src any) error { return scanJSON(src, (*map[string]any)(d)) }

// Value implements driver.Valuer.
func (d Details) Value() (driver.Value, error) {
	if d == nil {
		d = Details{}
	}
	return valueJSON(d)
}

// scanJSON decodes JSON text into dst. NULL leaves dst empty (nil).
func scanJSON[T any](src any, dst *T) error {
	var text []byte
	switch v := src.(type) {
	case nil:
		var zero T
		*dst = zero
		return nil
	case string:
		text = []byte(v)
	case []byte:
		text = v
	default:
		return fmt.Errorf("store: cannot scan %T into %T", src, dst)
	}
	// Decode into a fresh value so a failed scan leaves dst untouched and
	// a reused destination never keeps keys from an earlier row.
	var out T
	if err := json.Unmarshal(text, &out); err != nil {
		return fmt.Errorf("store: scan JSON into %T: %w", dst, err)
	}
	*dst = out
	return nil
}

// valueJSON encodes v as compact JSON text, without HTML escaping.
func valueJSON(v any) (driver.Value, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("store: encode JSON: %w", err)
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

// RawJSON is a JSON column read and written as it is, such as a service's
// settings. NULL reads as nil and nil writes NULL.
type RawJSON []byte

// Scan implements sql.Scanner.
func (r *RawJSON) Scan(src any) error {
	switch v := src.(type) {
	case nil:
		*r = nil
	case string:
		*r = RawJSON(v)
	case []byte:
		*r = append(RawJSON(nil), v...)
	default:
		return fmt.Errorf("store: can't read %T as JSON", src)
	}
	return nil
}

// Value implements driver.Valuer.
func (r RawJSON) Value() (driver.Value, error) {
	if r == nil {
		return nil, nil
	}
	return string(r), nil
}
