package api

import "encoding/json"

// Field is a request key that records whether the body carried it. Decoding
// calls UnmarshalJSON only for a key that is present, so Set tells a missing
// key from an explicit null (Set with a nil Value).
type Field[T any] struct {
	Set   bool
	Value *T
}

func (f *Field[T]) UnmarshalJSON(b []byte) error {
	f.Set = true
	if string(b) == "null" {
		f.Value = nil
		return nil
	}
	f.Value = new(T)
	return json.Unmarshal(b, f.Value)
}

// orZero is the value, or the zero value for a missing key or null.
func (f Field[T]) orZero() T {
	var zero T
	if f.Value == nil {
		return zero
	}
	return *f.Value
}

// present reports whether the key was sent with a value other than null.
func (f Field[T]) present() bool { return f.Set && f.Value != nil }

// requireKeys adds an "is required" error for every key the body left out.
// A key that may be null passes with null; the others need a value.
func requireKeys(keys ...key) map[string][]string {
	errs := map[string][]string{}
	for _, k := range keys {
		if !k.set {
			errs[k.name] = []string{"is required"}
		}
	}
	return errs
}

type key struct {
	name string
	set  bool
}

// required is a key that must carry a value; nullable is one that may be null.
func required[T any](name string, f Field[T]) key { return key{name, f.present()} }
func nullable[T any](name string, f Field[T]) key { return key{name, f.Set} }
