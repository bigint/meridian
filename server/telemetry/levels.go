package telemetry

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"strings"

	"github.com/bigint/meridian/proto"
)

const (
	maxAttrKeys  = 64
	maxAttrValue = 1 << 10
)

var leadingLevels = [7]string{"debug", "info", "warn", "warning", "error", "fatal", "panic"}

// Attributes are a JSON log line's fields, flattened to dotted names.
type Attributes = map[string]string

// level is a log line's level, and its fields when it is a JSON object (else nil).
func level(line string, stream string) (string, Attributes) {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "{") {
		if fields, ok := object(trimmed); ok {
			attributes := Attributes{}
			flatten(attributes, "", fields)
			level := ""
			for _, key := range []string{"level", "severity", "lvl"} {
				raw, ok := fields[key]
				if !ok {
					continue
				}
				var word string
				if json.Unmarshal(raw, &word) != nil {
					continue
				}
				if normal, ok := normalize(word); ok {
					level = normal
					break
				}
			}
			if level == "" {
				level = fallback(trimmed, stream)
			}
			return level, attributes
		}
	}
	return fallback(line, stream), nil
}

// object reads a JSON object's fields, leaving each value as it was sent.
func object(text string) (map[string]jsontext.Value, bool) {
	var fields map[string]jsontext.Value
	if err := json.Unmarshal([]byte(text), &fields, jsontext.AllowDuplicateNames(true)); err != nil {
		return nil, false
	}
	if fields == nil {
		return nil, false
	}
	return fields, true
}

func fallback(line string, stream string) string {
	if word, ok := leading(line); ok {
		if level, ok := normalize(word); ok {
			return level
		}
	}
	if stream == "stderr" {
		return "error"
	}
	return "info"
}

// leading is the line's first word if it names a level; the whole word, so
// "information" is none.
func leading(line string) (string, bool) {
	rest := strings.TrimLeft(line, "[ \t\n\r\x0c")
	end := len(rest)
	for i := 0; i < len(rest); i++ {
		c := rest[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			end = i
			break
		}
	}
	word := rest[:end]
	for _, level := range leadingLevels {
		if strings.EqualFold(level, word) {
			return word, true
		}
	}
	return "", false
}

func normalize(word string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(word)) {
	case "debug", "trace":
		return "debug", true
	case "info":
		return "info", true
	case "warn", "warning":
		return "warn", true
	case "error", "err", "fatal", "panic", "critical":
		return "error", true
	}
	return "", false
}

// flatten goes in key order, so the cap keeps the same keys every time; numbers keep
// the text they were sent as.
func flatten(out Attributes, prefix string, fields map[string]jsontext.Value) {
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		if len(out) >= maxAttrKeys {
			return
		}
		name := proto.Cut(prefix+key, maxAttrValue)
		raw := fields[key]
		var value string
		switch raw.Kind() {
		case '{':
			if nested, ok := object(string(raw)); ok {
				flatten(out, name+".", nested)
			}
			continue
		case '"':
			_ = json.Unmarshal(raw, &value)
		case '[':
			value = compact(raw)
		default:
			value = string(raw)
		}
		out[name] = proto.Cut(value, maxAttrValue)
	}
}

// compact writes a list again with no spaces and object keys sorted.
func compact(raw jsontext.Value) string {
	var list any
	if json.Unmarshal(raw, &list, jsontext.AllowDuplicateNames(true)) != nil {
		return ""
	}
	text, err := json.Marshal(list, json.Deterministic(true))
	if err != nil {
		return ""
	}
	return string(text)
}
