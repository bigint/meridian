// Package templates holds the files Meridian writes into repositories or
// shows to copy: the CI workflow, Kaji configs, the agent's accessories and
// the Dockerfile notes for each kind of app. Every %{name} is replaced.
package templates

import (
	"embed"
	"regexp"
)

//go:embed github kaji dockerfiles
var files embed.FS

var placeholder = regexp.MustCompile(`%\{(\w+)\}`)

// notes is a template's own comment on its variables: from "#" and
// "# Variables (Meridian fills these in):" through the "#   …" lines after
// it. It is for whoever edits the template, so nothing rendered keeps it.
var notes = regexp.MustCompile(`(?m)^#\n# Variables \(Meridian fills these in\):\n(?:#   .*\n)*`)

// raw is the template at name without its notes.
func raw(name string) string {
	b, err := files.ReadFile(name)
	if err != nil {
		panic("templates: " + err.Error())
	}
	return notes.ReplaceAllString(string(b), "")
}

// Render is the template at name with every %{key} replaced by vars[key].
// It panics on a template or a key that isn't there: both are bugs.
func Render(name string, vars map[string]string) string {
	return placeholder.ReplaceAllStringFunc(raw(name), func(m string) string {
		key := placeholder.FindStringSubmatch(m)[1]
		v, ok := vars[key]
		if !ok {
			panic("templates: " + name + " needs " + key)
		}
		return v
	})
}

// Read is a template's text as it is, without its notes.
func Read(name string) string { return raw(name) }
