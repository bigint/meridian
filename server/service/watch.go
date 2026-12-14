package service

// Gitignore patterns, in part: `#`, `\` escapes and `[…]` classes are refused rather than misread.

import (
	"strings"
)

func watchUnsupported(pattern string) (string, bool) {
	switch {
	case strings.HasPrefix(pattern, "#"):
		return "can't start with #: watch paths have no comments", true
	case strings.Contains(pattern, `\`):
		return `can't use \: watch paths have no escapes`, true
	case strings.ContainsAny(pattern, "[]"):
		return "can't use [ or ]: watch paths have no character classes", true
	}
	return "", false
}

// WatchPatterns is the watch paths, else everything under the root directory, the build's
// context; empty when every push deploys.
func (s Settings) WatchPatterns() []string {
	if len(s.WatchPaths) > 0 {
		return append([]string(nil), s.WatchPaths...)
	}
	var dir []string
	if s.Source.RootDir != nil {
		for _, part := range strings.Split(*s.Source.RootDir, "/") {
			switch part {
			case "", ".":
			case "..":
				if len(dir) > 0 {
					dir = dir[:len(dir)-1]
				}
			default:
				dir = append(dir, part)
			}
		}
	}
	if len(dir) == 0 {
		return nil
	}
	return []string{"/" + strings.Join(dir, "/")}
}

func Watches(patterns []string, files []string) bool {
	parsed := make([]pattern, 0, len(patterns))
	for _, p := range patterns {
		parsed = append(parsed, newPattern(p))
	}
	for _, file := range files {
		var path []string
		for _, part := range strings.Split(file, "/") {
			if part != "" {
				path = append(path, part)
			}
		}
		// The last pattern that matches decides.
		for i := len(parsed) - 1; i >= 0; i-- {
			if parsed[i].Matches(path) {
				if !parsed[i].Negated {
					return true
				}
				break
			}
		}
	}
	return false
}

type pattern struct {
	Negated  bool
	Segments []string
}

func newPattern(raw string) pattern {
	raw = strings.TrimSpace(raw)
	negated := false
	if rest, ok := strings.CutPrefix(raw, "!"); ok {
		negated = true
		raw = rest
	}
	anchored := strings.Contains(strings.TrimRight(raw, "/"), "/")
	var segments []string
	if !anchored {
		segments = append(segments, "**")
	}
	for _, part := range strings.Split(raw, "/") {
		if part == "" || part == "." {
			continue
		}
		// Runs of `**` match what one does.
		if part == "**" && len(segments) > 0 && segments[len(segments)-1] == "**" {
			continue
		}
		segments = append(segments, part)
	}
	return pattern{Negated: negated, Segments: segments}
}

func (p pattern) Matches(path []string) bool {
	if len(p.Segments) == 0 {
		return false
	}
	for end := 1; end <= len(path); end++ {
		if glob(p.Segments, path[:end]) {
			return true
		}
	}
	return false
}

func glob(pattern []string, path []string) bool {
	if len(pattern) == 0 {
		return len(path) == 0
	}
	first, rest := pattern[0], pattern[1:]
	if first == "**" {
		for skip := 0; skip <= len(path); skip++ {
			if glob(rest, path[skip:]) {
				return true
			}
		}
		return false
	}
	return len(path) > 0 && segment(first, path[0]) && glob(rest, path[1:])
}

func segment(pattern string, name string) bool {
	p, n := []rune(pattern), []rune(name)
	pi, ni := 0, 0
	// The last `*` and how much of the name it took, to backtrack to.
	starAt, starTaken, haveStar := 0, 0, false
	for ni < len(n) {
		switch {
		case pi < len(p) && p[pi] == '*':
			starAt, starTaken, haveStar = pi, ni, true
			pi++
		case pi < len(p) && (p[pi] == '?' || p[pi] == n[ni]):
			pi++
			ni++
		case haveStar:
			pi = starAt + 1
			ni = starTaken + 1
			starTaken++
		default:
			return false
		}
	}
	for _, c := range p[pi:] {
		if c != '*' {
			return false
		}
	}
	return true
}
