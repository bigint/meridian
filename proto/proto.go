// Package proto holds the wire types and helpers shared by two or more Meridian programs: the
// server, the node, the proxy and the builder.
package proto

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"unicode/utf8"
)

// SHA256Hex is the SHA-256 of data, in lower-case hex.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Cut is text's first limit bytes, shortened to end on a whole character.
func Cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit]
}

// SamePtr is true when both are nil, or both are set and equal.
func SamePtr[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// UnknownWord is a word that names none of an enum's values.
type UnknownWord struct {
	Kind string
	Word string
}

func (e *UnknownWord) Error() string {
	return fmt.Sprintf("unknown %s %q", e.Kind, e.Word)
}

// redacted stands in for a secret when a value is printed.
const redacted = "<redacted>"

// redactValues keeps a map's keys and hides its values, which may be secret.
func redactValues(values map[string]string) map[string]string {
	shown := make(map[string]string, len(values))
	for key := range values {
		shown[key] = redacted
	}
	return shown
}
