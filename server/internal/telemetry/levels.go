// Package telemetry is the server's side of POST /agent/telemetry: agents'
// batches of metrics, logs and requests, stamped with the node's ID and
// inserted into ClickHouse, and the build logs Meridian writes itself.
package telemetry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const (
	maxAttrKeys  = 64
	maxAttrValue = 1 << 10
)

var leadingLevel = regexp.MustCompile(`(?i)^[\[\s]*(debug|info|warn|warning|error|fatal|panic)\b`)

// Level is a log line's level and attributes. A JSON line's level, severity
// or lvl field decides the level; else a leading DEBUG, INFO, WARN, ERROR,
// FATAL or PANIC word; else info for stdout and error for stderr. A line
// that is a JSON object also has its fields as attributes, nested keys
// joined with ".", at most 64 of them, values cut at 1 KiB.
func Level(line string, stream string) (level string, attrs map[string]string) {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		dec := json.NewDecoder(strings.NewReader(trimmed))
		dec.UseNumber()
		if err := dec.Decode(&obj); err == nil && !dec.More() {
			attrs = map[string]string{}
			flatten(attrs, "", obj)
			for _, k := range []string{"level", "severity", "lvl"} {
				if s, ok := obj[k].(string); ok {
					if l, ok := normalize(s); ok {
						return l, attrs
					}
				}
			}
			return fallback(trimmed, stream), attrs
		}
	}
	return fallback(line, stream), nil
}

func fallback(line, stream string) string {
	if m := leadingLevel.FindStringSubmatch(line); m != nil {
		l, _ := normalize(m[1])
		return l
	}
	if stream == "stderr" {
		return "error"
	}
	return "info"
}

func normalize(s string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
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

// flatten adds obj's fields to dst in key order, so the 64-key cap keeps the
// same keys every time.
func flatten(dst map[string]string, prefix string, obj map[string]any) {
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if len(dst) >= maxAttrKeys {
			return
		}
		name := clip(prefix+k, maxAttrValue)
		switch v := obj[k].(type) {
		case map[string]any:
			flatten(dst, name+".", v)
		case string:
			dst[name] = clip(v, maxAttrValue)
		case nil:
			dst[name] = "null"
		case json.Number:
			dst[name] = clip(v.String(), maxAttrValue)
		case bool:
			dst[name] = clip(fmt.Sprint(v), maxAttrValue)
		default:
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			_ = enc.Encode(v)
			dst[name] = clip(strings.TrimSpace(b.String()), maxAttrValue)
		}
	}
}

// clip cuts s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !isStart(s[n]) {
		n--
	}
	return s[:n]
}

func isStart(b byte) bool { return b&0xC0 != 0x80 }
