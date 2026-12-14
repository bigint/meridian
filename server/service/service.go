package service

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
	"github.com/bigint/meridian/server/form"
)

const defaultPort int64 = 8080

const (
	maxPath       = 255
	maxWatchPaths = 100
)

// Kept short: a node applies units one at a time, so a container that never answers holds up the node.
const defaultHealthTimeout int64 = 60

var maxHealthTimeout = int64(proto.MaxHealthTimeout.Seconds())

// In MiB: a quarter of a GiB to 8 GiB.
const (
	memoryMibMin     int64 = 256
	memoryMibMax     int64 = 8192
	defaultMemoryMib int64 = 1024
)

// In thousandths of a core: a quarter of a core to 8 cores.
const (
	cpuMillicoresMin     int64 = 250
	cpuMillicoresMax     int64 = 8000
	defaultCPUMillicores int64 = 1000
)

// Settings is a service's settings, as the UI edits them and a deployment keeps them.
type Settings struct {
	Source       Source  `json:"source"`
	BuildCommand *string `json:"build_command,omitzero"`
	StartCommand *string `json:"start_command,omitzero"`
	Port         int64   `json:"port"`
	// Path a new container must answer 2xx or 3xx at before it takes traffic; none waits for its port.
	HealthPath *string `json:"health_path,omitzero"`
	// Seconds a new container has to pass its health check: 1 to 600.
	HealthTimeout int64   `json:"health_timeout"`
	Restart       Restart `json:"restart"`
	AutoDeploy    bool    `json:"auto_deploy"`
	// With a volume it runs on one node.
	Volume *Volume `json:"volume,omitzero"`
	// Memory limit per container, in MiB: 256 to 8192.
	MemoryMib int64 `json:"memory_mib"`
	// CPU limit per container, in thousandths of a core: 250 to 8000.
	CPUMillicores int64 `json:"cpu_millicores"`
	// Gitignore-style patterns a push must change to deploy, `!` to exclude; empty is the whole root directory.
	WatchPaths []string `json:"watch_paths,omitempty"`
}

// Volume is a service's volume.
type Volume struct {
	Path string `json:"path"`
	// New on every attach; the Docker volume is named after it.
	ID uuid.UUID `json:"id"`
}

// Source is a GitHub branch Meridian builds, or an image built elsewhere; parts that don't apply are left out.
type Source struct {
	Kind SourceKind `json:"kind"`
	// `owner/name`.
	Repo   *string `json:"repo,omitzero"`
	Branch *string `json:"branch,omitzero"`
	// The directory to build in; none is the repository root.
	RootDir *string `json:"root_dir,omitzero"`
	// Relative to RootDir; none uses its `Dockerfile` if there is one, else Railpack.
	DockerfilePath *string `json:"dockerfile_path,omitzero"`
	// A full image reference with a tag or a digest.
	Image *string `json:"image,omitzero"`
}

// SourceKind is where a service's image comes from.
type SourceKind string

const (
	// SourceKindRepo is a GitHub branch, which Meridian builds.
	SourceKindRepo SourceKind = "repo"
	// SourceKindImage is an image built elsewhere.
	SourceKindImage SourceKind = "image"
)

func (k SourceKind) String() string {
	return string(k)
}

// UnmarshalText refuses any kind but repo and image.
func (k *SourceKind) UnmarshalText(text []byte) error {
	switch word := SourceKind(text); word {
	case SourceKindRepo, SourceKindImage:
		*k = word
		return nil
	}
	return fmt.Errorf("source kind %q is not repo or image", text)
}

// Restart is what Docker does when the service's container exits.
type Restart struct {
	Policy     proto.RestartPolicy `json:"policy"`
	MaxRetries int64               `json:"max_retries"`
}

// SameText is true when both are nil, or both are set and equal.
func SameText(a, b *string) bool {
	return same(a, b)
}

// SameVolume is true when both are nil, or both are set and equal.
func SameVolume(a, b *Volume) bool {
	return same(a, b)
}

func same[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// Equal is true when every part is the same.
func (s Source) Equal(other Source) bool {
	return s.Kind == other.Kind &&
		SameText(s.Repo, other.Repo) &&
		SameText(s.Branch, other.Branch) &&
		SameText(s.RootDir, other.RootDir) &&
		SameText(s.DockerfilePath, other.DockerfilePath) &&
		SameText(s.Image, other.Image)
}

// Equal is true when every setting is the same.
func (s Settings) Equal(other Settings) bool {
	return s.Source.Equal(other.Source) &&
		SameText(s.BuildCommand, other.BuildCommand) &&
		SameText(s.StartCommand, other.StartCommand) &&
		s.Port == other.Port &&
		SameText(s.HealthPath, other.HealthPath) &&
		s.HealthTimeout == other.HealthTimeout &&
		s.Restart == other.Restart &&
		s.AutoDeploy == other.AutoDeploy &&
		SameVolume(s.Volume, other.Volume) &&
		s.MemoryMib == other.MemoryMib &&
		s.CPUMillicores == other.CPUMillicores &&
		slices.Equal(s.WatchPaths, other.WatchPaths)
}

// SameBranch is true when both build the same branch of the same repository.
func (s Source) SameBranch(other Source) bool {
	return SameText(s.Repo, other.Repo) && SameText(s.Branch, other.Branch)
}

// ImageRef is the image an image service runs.
func (s Source) ImageRef() (string, bool) {
	if s.Image == nil || s.Kind != SourceKindImage {
		return "", false
	}
	return *s.Image, true
}

// RepoBranch is the repository and branch a repository service builds.
func (s Source) RepoBranch() (string, string, bool) {
	if s.Kind != SourceKindRepo || s.Repo == nil || s.Branch == nil {
		return "", "", false
	}
	return *s.Repo, *s.Branch, true
}

func isASCIILower(c rune) bool {
	return c >= 'a' && c <= 'z'
}

func isASCIIDigit(c rune) bool {
	return c >= '0' && c <= '9'
}

func isASCIIAlpha(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// ValidName: lowercase letters, digits and -, starting with a letter, at most 31.
func ValidName(name string) bool {
	if name == "" || len(name) > 31 {
		return false
	}
	for i, c := range name {
		if i == 0 {
			if !isASCIILower(c) {
				return false
			}
			continue
		}
		if !isASCIILower(c) && !isASCIIDigit(c) && c != '-' {
			return false
		}
	}
	return true
}

// ValidVariableName: letters, digits and _, not starting with a digit.
func ValidVariableName(name string) bool {
	if name == "" {
		return false
	}
	for i, c := range name {
		if i == 0 {
			if !isASCIIAlpha(c) && c != '_' {
				return false
			}
			continue
		}
		if !isASCIIAlpha(c) && !isASCIIDigit(c) && c != '_' {
			return false
		}
	}
	return true
}

func validRepoPart(part string) bool {
	if part == "" {
		return false
	}
	for _, c := range part {
		if !isASCIIAlpha(c) && !isASCIIDigit(c) && c != '_' && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

func validRepo(repo string) bool {
	owner, name, ok := strings.Cut(repo, "/")
	return ok && validRepoPart(owner) && validRepoPart(name)
}

// DefaultSettings is a new service's settings.
func DefaultSettings(kind SourceKind) Settings {
	return Settings{
		Source:        Source{Kind: kind},
		Port:          defaultPort,
		HealthTimeout: defaultHealthTimeout,
		Restart: Restart{
			Policy:     proto.RestartPolicyOnFailure,
			MaxRetries: 10,
		},
		AutoDeploy:    kind == SourceKindRepo,
		MemoryMib:     defaultMemoryMib,
		CPUMillicores: defaultCPUMillicores,
	}
}

// Validate is nil, or the form.FieldErrors that say what is wrong.
func (s Settings) Validate() error {
	var bad form.FieldErrors
	source := s.Source
	if source.Kind != SourceKindRepo && source.Kind != SourceKindImage {
		bad.Add("kind", "must be repo or image")
	}
	if source.Kind == SourceKindImage {
		switch {
		case source.Image == nil:
			bad.Add("image", "is required")
		case !hasTag(*source.Image):
			bad.Add("image", "needs a tag, such as :latest, or a digest")
		}
	} else {
		switch {
		case source.Repo == nil:
			bad.Add("repo", "is required")
		case !validRepo(*source.Repo):
			bad.Add("repo", "must be owner/name")
		}
		switch {
		case source.Branch == nil:
			bad.Add("branch", "is required")
		case len(*source.Branch) > maxPath:
			bad.Add("branch", "is at most 255 characters")
		}
		if source.RootDir != nil {
			dir := *source.RootDir
			if strings.HasPrefix(dir, "/") || strings.HasSuffix(dir, "/") {
				bad.Add("root_dir", "has no leading or trailing slash")
			} else if leavesRoot(dir) {
				bad.Add("root_dir", "can't leave the repository")
			}
		}
		if source.DockerfilePath != nil {
			file := *source.DockerfilePath
			if strings.HasPrefix(file, "/") || strings.HasSuffix(file, "/") {
				bad.Add("dockerfile_path", "has no leading or trailing slash")
			} else if leavesRoot(file) {
				bad.Add("dockerfile_path", "can't leave the root directory")
			} else if len(file) > maxPath {
				bad.Add("dockerfile_path", "is at most 255 characters")
			}
		}
	}
	if s.Port < 1 || s.Port > 65535 {
		bad.Add("port", "must be between 1 and 65535")
	}
	if s.HealthPath != nil && !strings.HasPrefix(*s.HealthPath, "/") {
		bad.Add("health_path", "starts with /")
	}
	if s.HealthTimeout < 1 || s.HealthTimeout > maxHealthTimeout {
		bad.Add("health_timeout", "must be between 1 and 600 seconds")
	}
	switch s.Restart.Policy {
	case proto.RestartPolicyNo, proto.RestartPolicyOnFailure, proto.RestartPolicyAlways:
	default:
		bad.Add("policy", "must be no, on-failure or always")
	}
	if s.Restart.MaxRetries < 0 {
		bad.Add("max_retries", "can't be negative")
	}
	if s.Volume != nil {
		if err := CheckVolumePath(s.Volume.Path); err != nil {
			bad.Add("volume", err.Error())
		}
	}
	if s.MemoryMib < memoryMibMin || s.MemoryMib > memoryMibMax {
		bad.Add("memory_mib", "must be between 256 and 8192 MiB")
	}
	if s.CPUMillicores < cpuMillicoresMin || s.CPUMillicores > cpuMillicoresMax {
		bad.Add("cpu_millicores", "must be between 0.25 and 8 cores")
	}
	if err := checkWatchPaths(s.WatchPaths); err != nil {
		bad.Add("watch_paths", err.Error())
	}
	return bad.Err()
}

// NeedsBuild is true when next builds a different image.
func (s Settings) NeedsBuild(next Settings) bool {
	return !s.Source.Equal(next.Source) ||
		!SameText(s.BuildCommand, next.BuildCommand) ||
		!SameText(s.StartCommand, next.StartCommand)
}

func (s Settings) HasVolume() bool {
	return s.Volume != nil
}

// CheckVolumePath: a colon or a comma would break the container's mount option.
func CheckVolumePath(path string) error {
	if !strings.HasPrefix(path, "/") {
		return errors.New("starts with /")
	}
	if len(path) > maxPath {
		return errors.New("is at most 255 characters")
	}
	for _, c := range path {
		if !isASCIIAlpha(c) && !isASCIIDigit(c) && !strings.ContainsRune("/._-", c) {
			return errors.New("uses only letters, digits and / . _ -")
		}
	}
	parts := strings.Split(path, "/")
	if slices.Contains(parts, "..") {
		return errors.New("can't contain ..")
	}
	onlyRoot := true
	for _, part := range parts {
		if part != "" && part != "." {
			onlyRoot = false
		}
	}
	if onlyRoot {
		return errors.New("can't be /")
	}
	return nil
}

func checkWatchPaths(paths []string) error {
	if len(paths) > maxWatchPaths {
		return errors.New("are at most 100")
	}
	for _, path := range paths {
		trimmed := strings.TrimSpace(path)
		if trimmed == "" || trimmed == "!" {
			return errors.New("can't be blank")
		}
		if trimmed != path {
			return errors.New("have no leading or trailing spaces")
		}
		if len(path) > maxPath {
			return errors.New("are at most 255 characters each")
		}
		if why, ok := watchUnsupported(path); ok {
			return errors.New(why)
		}
	}
	return nil
}

func leavesRoot(dir string) bool {
	depth := 0
	for _, part := range strings.Split(dir, "/") {
		switch part {
		case "", ".":
		case "..":
			if depth == 0 {
				return true
			}
			depth--
		default:
			depth++
		}
	}
	return false
}

// hasTag: a colon before the last slash is a registry's port, not a tag.
func hasTag(reference string) bool {
	if strings.Contains(reference, "@") {
		return true
	}
	last := reference
	if at := strings.LastIndex(reference, "/"); at >= 0 {
		last = reference[at+1:]
	}
	return strings.Contains(last, ":") && !strings.HasSuffix(last, ":")
}
