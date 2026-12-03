package store

import (
	"database/sql/driver"
	"fmt"
	"time"
)

// Layout is how every datetime is stored: UTC text, to the microsecond, so
// it sorts as text.
const Layout = "2006-01-02 15:04:05.000000"

// layouts accepted when reading; the first is what we write.
var readLayouts = []string{Layout, "2006-01-02 15:04:05"}

// Time is a time.Time stored as UTC text in Layout.
type Time struct{ time.Time }

// Scan implements sql.Scanner for text, bytes and time.Time values.
func (t *Time) Scan(src any) error {
	switch v := src.(type) {
	case string:
		return t.parse(v)
	case []byte:
		return t.parse(string(v))
	case time.Time:
		t.Time = v.UTC()
		return nil
	}
	return fmt.Errorf("store: cannot scan %T into Time", src)
}

func (t *Time) parse(s string) error {
	for _, layout := range readLayouts {
		if parsed, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			t.Time = parsed
			return nil
		}
	}
	return fmt.Errorf("store: cannot parse %q as a time", s)
}

// Value implements driver.Valuer, always writing UTC text.
func (t Time) Value() (driver.Value, error) {
	return t.UTC().Format(Layout), nil
}

// NullTime is a Time that may be NULL.
type NullTime struct {
	Time  Time
	Valid bool
}

// Scan implements sql.Scanner.
func (n *NullTime) Scan(src any) error {
	if src == nil {
		n.Time, n.Valid = Time{}, false
		return nil
	}
	if err := n.Time.Scan(src); err != nil {
		return err
	}
	n.Valid = true
	return nil
}

// Value implements driver.Valuer.
func (n NullTime) Value() (driver.Value, error) {
	if !n.Valid {
		return nil, nil
	}
	return n.Time.Value()
}
