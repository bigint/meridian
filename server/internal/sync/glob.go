package sync

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/bigint/meridian/kaji/appconfig"
)

// destinationFile is a config's destination overlay: deploy/web.staging.yml.
// Kaji looks for <base>.<destination> with the base's own extension, so a
// .yaml base's overlay ends in .yaml.
var destinationFile = regexp.MustCompile(`\.([^./]+)(\.ya?ml)\z`)

// yamlSuffix is the end of a config's path that a destination or a version
// replaces.
var yamlSuffix = regexp.MustCompile(`\.ya?ml\z`)

// ConfigPaths is each config among paths that matches a glob, with its
// destinations, sorted: {"deploy/web.yml": ["production", "staging"],
// "deploy/blog.yml": [""]}. "" stands for no destination. A matched path
// ending .<destination>.yml (or .yaml) is a destination file when the same
// path without .<destination>, with the same extension, also matched;
// otherwise it is a config of its own.
func ConfigPaths(globs, paths []string) map[string][]string {
	matched := map[string]bool{}
	var order []string
	for _, path := range paths {
		if !strings.HasSuffix(path, ".yml") && !strings.HasSuffix(path, ".yaml") {
			continue
		}
		if slices.ContainsFunc(globs, func(glob string) bool { return fnmatch(glob, path) }) && !matched[path] {
			matched[path] = true
			order = append(order, path)
		}
	}

	configs := map[string][]string{}
	for _, path := range order {
		if _, _, ok := baseOf(path, matched); !ok {
			configs[path] = nil
		}
	}
	for _, path := range order {
		base, destination, ok := baseOf(path, matched)
		if _, isConfig := configs[base]; ok && isConfig {
			configs[base] = append(configs[base], destination)
		}
	}
	for base, destinations := range configs {
		if len(destinations) == 0 {
			configs[base] = []string{""}
		} else {
			slices.Sort(destinations)
		}
	}
	return configs
}

// baseOf is the config a destination file overlays, and its destination.
func baseOf(path string, matched map[string]bool) (base, destination string, ok bool) {
	m := destinationFile.FindStringSubmatchIndex(path)
	if m == nil {
		return "", "", false
	}
	destination = path[m[2]:m[3]]
	if !validDestination(destination) {
		return "", "", false
	}
	if base := path[:m[0]] + path[m[4]:m[5]]; matched[base] {
		return base, destination, true
	}
	return "", "", false
}

// validDestination is a destination the parser may be given: one Kaji
// accepts, so a file named otherwise is read as a config of its own. Kaji
// opens <base>.<destination>.<ext>, and its rule keeps that file beside the
// base.
func validDestination(d string) bool {
	return appconfig.ValidDestination(d)
}

// DestinationPath is the destination's overlay of the config at path, with
// the same extension: deploy/web.yml with staging is deploy/web.staging.yml,
// deploy/api.yaml with eu is deploy/api.eu.yaml.
func DestinationPath(path, destination string) string {
	ext := yamlSuffix.FindString(path)
	if ext == "" {
		ext = ".yml"
	}
	return yamlSuffix.ReplaceAllLiteralString(path, "") + "." + destination + ext
}

// VersionPath is the version file beside the config, for the destination
// ("" for none): deploy/web.production.version, or deploy/web.version.
func VersionPath(path, destination string) string {
	suffix := ".version"
	if destination != "" {
		suffix = "." + destination + suffix
	}
	return yamlSuffix.ReplaceAllLiteralString(path, suffix)
}

// fnmatch is Ruby's File.fnmatch?(glob, path, File::FNM_PATHNAME |
// File::FNM_EXTGLOB), ported from dir.c: braces expand first, then each
// alternative is matched a path segment at a time. * and ? never match a "/"
// or a leading ".", and "**/" matches any number of directories that do not
// start with ".".
func fnmatch(glob, path string) bool {
	return braceExpand(glob, func(pattern string) bool { return fnmatchPath(pattern, path) })
}

// braceExpand calls fn with each expansion of the first {a,b} in pattern,
// recursively, until fn returns true. A pattern with an unclosed brace has no
// expansion, and so matches nothing (ruby_brace_expand).
func braceExpand(pattern string, fn func(string) bool) bool {
	lbrace, rbrace, nest := -1, -1, 0
	for i := 0; i < len(pattern); {
		switch c := pattern[i]; {
		case c == '{':
			if nest == 0 {
				lbrace = i
			}
			nest++
		case c == '}' && lbrace >= 0:
			if nest--; nest == 0 {
				rbrace = i
			}
		case c == '\\':
			if i++; i >= len(pattern) {
				i = len(pattern)
				continue
			}
		}
		if rbrace >= 0 {
			break
		}
		i += charLen(pattern, i)
	}

	switch {
	case lbrace < 0:
		return fn(pattern)
	case rbrace < 0:
		return false
	}
	prefix, suffix := pattern[:lbrace], pattern[rbrace+1:]
	for p := lbrace; p < rbrace; {
		p++
		start := p
		nest := 0
		for p < rbrace && (pattern[p] != ',' || nest != 0) {
			switch pattern[p] {
			case '{':
				nest++
			case '}':
				nest--
			case '\\':
				if p++; p == rbrace {
					continue
				}
			}
			p += charLen(pattern, p)
		}
		if braceExpand(prefix+pattern[start:p]+suffix, fn) {
			return true
		}
	}
	return false
}

// fnmatchPath matches pattern against path a segment at a time, retrying
// after the last "**/" one directory further on when a segment fails.
func fnmatchPath(pattern, path string) bool {
	p, s := 0, 0
	ptmp, stmp := -1, -1
	for {
		if strings.HasPrefix(pattern[p:], "**/") {
			for strings.HasPrefix(pattern[p:], "**/") {
				p += 3
			}
			ptmp, stmp = p, s
		}
		if np, ns, ok := fnmatchSegment(pattern, p, path, s); ok {
			p, s = np, ns
			for s < len(path) && path[s] != '/' {
				s += charLen(path, s)
			}
			if p < len(pattern) && s < len(path) {
				p++
				s++
				continue
			}
			if p >= len(pattern) && s >= len(path) {
				return true
			}
		}
		// Try the "**/" one directory deeper, never into a dot directory.
		if ptmp >= 0 && stmp < len(path) && path[stmp] != '.' {
			for stmp < len(path) && path[stmp] != '/' {
				stmp += charLen(path, stmp)
			}
			if stmp < len(path) {
				stmp++
				p, s = ptmp, stmp
				continue
			}
		}
		return false
	}
}

// fnmatchSegment matches one segment of pattern, from p, against path from s
// (fnmatch_helper). It returns where each stopped.
func fnmatchSegment(pattern string, p int, path string, s int) (int, int, bool) {
	atEnd := func(str string, i int) bool { return i >= len(str) || str[i] == '/' }
	unescape := func(i int) int {
		if i < len(pattern) && pattern[i] == '\\' {
			return i + 1
		}
		return i
	}

	// A leading period is matched only by a period.
	if s < len(path) && path[s] == '.' {
		if u := unescape(p); u >= len(pattern) || pattern[u] != '.' {
			return p, s, false
		}
	}

	ptmp, stmp := -1, -1
	for {
		failed := false
		switch {
		case p < len(pattern) && pattern[p] == '*':
			for p < len(pattern) && pattern[p] == '*' {
				p++
			}
			if u := unescape(p); atEnd(pattern, u) {
				return u, s, true
			}
			if atEnd(path, s) {
				return p, s, false
			}
			ptmp, stmp = p, s
			continue
		case p < len(pattern) && pattern[p] == '?':
			if atEnd(path, s) {
				return p, s, false
			}
			p++
			s += charLen(path, s)
			continue
		case p < len(pattern) && pattern[p] == '[':
			if atEnd(path, s) {
				return p, s, false
			}
			if t, ok := bracket(pattern, p+1, path, s); ok {
				p = t
				s += charLen(path, s)
				continue
			}
			failed = true
		}

		if !failed {
			p = unescape(p)
			if atEnd(path, s) {
				return p, s, atEnd(pattern, p)
			}
			if !atEnd(pattern, p) {
				if r := charLen(pattern, p); r <= len(path)-s && pattern[p:p+r] == path[s:s+r] {
					p += r
					s += r
					continue
				}
			}
		}

		// Let the last * take one more character.
		if ptmp >= 0 {
			p = ptmp
			stmp += charLen(path, stmp)
			s = stmp
			continue
		}
		return p, s, false
	}
}

// bracket matches the character of path at s against the class in pattern
// that starts at p, just after "[". It returns where the class ends.
func bracket(pattern string, p int, path string, s int) (int, bool) {
	if p >= len(pattern) {
		return 0, false
	}
	not := false
	if pattern[p] == '!' || pattern[p] == '^' {
		not = true
		p++
	}
	c, _ := utf8.DecodeRuneInString(path[s:])
	ok := false
	for {
		if p >= len(pattern) {
			return 0, false
		}
		if pattern[p] == ']' {
			break
		}
		t1 := p
		if pattern[t1] == '\\' {
			t1++
		}
		if t1 >= len(pattern) {
			return 0, false
		}
		r1 := charLen(pattern, t1)
		if p = t1 + r1; p >= len(pattern) {
			return 0, false
		}
		if pattern[p] == '-' && (p+1 >= len(pattern) || pattern[p+1] != ']') {
			t2 := p + 1
			if t2 < len(pattern) && pattern[t2] == '\\' {
				t2++
			}
			if t2 >= len(pattern) {
				return 0, false
			}
			r2 := charLen(pattern, t2)
			p = t2 + r2
			if ok {
				continue
			}
			lo, _ := utf8.DecodeRuneInString(pattern[t1:])
			hi, _ := utf8.DecodeRuneInString(pattern[t2:])
			if strings.HasPrefix(path[s:], pattern[t1:t1+r1]) || strings.HasPrefix(path[s:], pattern[t2:t2+r2]) || (lo <= c && c <= hi) {
				ok = true
			}
			continue
		}
		if !ok && strings.HasPrefix(path[s:], pattern[t1:t1+r1]) {
			ok = true
		}
	}
	if ok == not {
		return 0, false
	}
	return p + 1, true
}

// charLen is the length in bytes of the character at s[i]: one for a byte
// that is not UTF-8.
func charLen(s string, i int) int {
	_, n := utf8.DecodeRuneInString(s[i:])
	return max(n, 1)
}
