// Package words is how Meridian names things in sentences: an app's name, a
// list of names, an anchor, and a machine word made readable.
package words

import "strings"

// AppName is an app's name: its service, with its destination when it has
// one, as "web · production".
func AppName(service, destination string) string {
	if destination == "" {
		return service
	}
	return service + " · " + destination
}

// Sentence joins items: "a", "a and b", "a, b, and c".
func Sentence(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	case 2:
		return items[0] + " and " + items[1]
	}
	return strings.Join(items[:len(items)-1], ", ") + ", and " + items[len(items)-1]
}

// Parameterize is lowercase words joined by "-": "Prod Infra" is "prod-infra".
func Parameterize(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
		} else {
			dash = true
		}
	}
	return b.String()
}

// Humanize is a machine word made readable: "in_progress" is "In progress".
func Humanize(s string) string {
	s = strings.ReplaceAll(s, "_", " ")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
