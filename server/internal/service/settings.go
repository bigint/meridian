// Package service is what a service is: its settings, checked, and its
// variables, sealed for a deployment.
package service

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

// Settings are a service's settings, as the UI edits them and a deployment
// keeps a copy of them.
type Settings struct {
	Source       Source  `json:"source"`
	BuildCommand string  `json:"build_command,omitempty"`
	StartCommand string  `json:"start_command,omitempty"`
	Port         int     `json:"port"`
	HealthPath   string  `json:"health_path,omitempty"`
	Restart      Restart `json:"restart"`
	AutoDeploy   bool    `json:"auto_deploy"`
}

// Source is where a service's image comes from: a GitHub repository's branch
// that Meridian builds, or an image someone else built.
type Source struct {
	Kind    string `json:"kind"`               // "repo" | "image"
	Repo    string `json:"repo,omitempty"`     // owner/name
	Branch  string `json:"branch,omitempty"`   //
	RootDir string `json:"root_dir,omitempty"` // "" is the repository's root
	Image   string `json:"image,omitempty"`    // a full reference with a tag or digest
	// InstallationID is the GitHub App installation that can read Repo.
	InstallationID int64 `json:"installation_id,omitempty"`
}

// Restart is what Docker does when the service's container exits.
type Restart struct {
	Policy     string `json:"policy"` // "no" | "on-failure" | "always"
	MaxRetries int    `json:"max_retries"`
}

const (
	KindRepo  = "repo"
	KindImage = "image"
)

var (
	namePattern     = regexp.MustCompile(`^[a-z][a-z0-9-]{0,30}$`)
	variablePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	repoPattern     = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
)

// ValidName says whether name may name a service or a project: lower case
// letters, digits and dashes, starting with a letter, at most 31 long.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// ValidVariableName says whether name may name a variable.
func ValidVariableName(name string) bool { return variablePattern.MatchString(name) }

// Defaults are a new service's settings for a source of kind.
func Defaults(kind string) Settings {
	return Settings{
		Source:     Source{Kind: kind},
		Port:       8080,
		Restart:    Restart{Policy: "on-failure", MaxRetries: 10},
		AutoDeploy: kind == KindRepo,
	}
}

// Validate says what, if anything, is wrong with s, one problem per line.
func (s Settings) Validate() error {
	var errs []error
	bad := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	switch s.Source.Kind {
	case KindRepo:
		switch {
		case s.Source.Repo == "":
			bad("repository is required")
		case !repoPattern.MatchString(s.Source.Repo):
			bad("repository must be owner/name")
		}
		if s.Source.Branch == "" {
			bad("branch is required")
		}
		if dir := s.Source.RootDir; dir != "" {
			clean := path.Clean(dir)
			switch {
			case strings.HasPrefix(dir, "/") || strings.HasSuffix(dir, "/"):
				bad("root directory has no leading or trailing slash")
			case clean == ".." || strings.HasPrefix(clean, "../"):
				bad("root directory can't leave the repository")
			}
		}
	case KindImage:
		switch {
		case s.Source.Image == "":
			bad("image is required")
		case !hasTag(s.Source.Image):
			bad("image needs a tag, such as :latest, or a digest")
		}
	default:
		bad("source must be a repository or an image")
	}
	if s.Port < 1 || s.Port > 65535 {
		bad("port must be between 1 and 65535")
	}
	if s.HealthPath != "" && !strings.HasPrefix(s.HealthPath, "/") {
		bad("health check path starts with /")
	}
	switch s.Restart.Policy {
	case "no", "on-failure", "always":
	default:
		bad("restart policy must be no, on-failure or always")
	}
	if s.Restart.MaxRetries < 0 {
		bad("max retries can't be negative")
	}
	return errors.Join(errs...)
}

// hasTag says whether ref names a tag or a digest. A colon before the last
// slash is a registry's port, not a tag.
func hasTag(ref string) bool {
	if strings.Contains(ref, "@") {
		return true
	}
	last := ref[strings.LastIndex(ref, "/")+1:]
	return strings.Contains(last, ":") && !strings.HasSuffix(last, ":")
}

// NeedsBuild says whether going from old to new needs a new image, not only a
// new container from the same image.
func NeedsBuild(old, new Settings) bool {
	return old.Source != new.Source || old.BuildCommand != new.BuildCommand || old.StartCommand != new.StartCommand
}
