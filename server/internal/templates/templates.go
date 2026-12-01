// Package templates holds the files Meridian writes into repositories: the
// CI workflow and Kamal configs. They are copies of the repository's
// templates/ directory (Go can embed only files under its module), and are
// filled in as Rails' Templates.render did: every %{name} is replaced.
package templates

import (
	"embed"
	"regexp"
)

//go:embed github kamal dockerfiles
var files embed.FS

var placeholder = regexp.MustCompile(`%\{(\w+)\}`)

// Render is the template at name with every %{key} replaced by vars[key].
// It panics on a template or a key that isn't there: both are bugs.
func Render(name string, vars map[string]string) string {
	raw, err := files.ReadFile(name)
	if err != nil {
		panic("templates: " + err.Error())
	}
	return placeholder.ReplaceAllStringFunc(string(raw), func(m string) string {
		key := placeholder.FindStringSubmatch(m)[1]
		v, ok := vars[key]
		if !ok {
			panic("templates: " + name + " needs " + key)
		}
		return v
	})
}

// Read is a template's text as it is.
func Read(name string) string {
	raw, err := files.ReadFile(name)
	if err != nil {
		panic("templates: " + err.Error())
	}
	return string(raw)
}
