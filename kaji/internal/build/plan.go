package build

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/bigint/meridian/kaji/nodeapi"
)

// RailpackFrontend is the BuildKit frontend that builds a Railpack plan. Its
// version matches the railpack binary in kaji's image.
const RailpackFrontend = "ghcr.io/railwayapp/railpack-frontend:v0.45.0"

// Cmd is one program a build runs.
type Cmd struct {
	Name string
	Args []string
}

func (c Cmd) String() string { return c.Name + " " + strings.Join(c.Args, " ") }

// Plan is the commands that build job from the repository checked out in
// dir and push it as job.Image. dir is <work>/src: the Railpack plan goes in
// <work>/plan and BuildKit's metadata in <work>/metadata.json.
//
// A Dockerfile in the root directory builds with BuildKit's Dockerfile
// frontend; otherwise Railpack plans the image, with the job's custom build
// and start commands.
func Plan(dir string, job nodeapi.BuildJob) ([]Cmd, error) {
	root, err := rootDir(dir, job.RootDir)
	if err != nil {
		return nil, err
	}
	work := filepath.Dir(dir)
	out := []string{
		"--output", "type=image,name=" + job.Image + ",push=true,registry.insecure=true",
		"--metadata-file", metadataPath(work),
	}
	if fi, err := os.Stat(filepath.Join(root, "Dockerfile")); err == nil && fi.Mode().IsRegular() {
		return []Cmd{{Name: "buildctl", Args: append([]string{"build",
			"--frontend", "dockerfile.v0",
			"--local", "context=" + root,
			"--local", "dockerfile=" + root,
		}, out...)}}, nil
	}

	plan := filepath.Join(work, "plan")
	prepare := []string{"prepare", root, "--plan-out", filepath.Join(plan, "railpack-plan.json")}
	if job.BuildCommand != "" {
		prepare = append(prepare, "--build-cmd", job.BuildCommand)
	}
	if job.StartCommand != "" {
		prepare = append(prepare, "--start-cmd", job.StartCommand)
	}
	return []Cmd{
		{Name: "railpack", Args: prepare},
		{Name: "buildctl", Args: append([]string{"build",
			"--frontend", "gateway.v0",
			"--opt", "source=" + RailpackFrontend,
			"--local", "context=" + root,
			"--local", "dockerfile=" + plan,
			"--opt", "filename=railpack-plan.json",
		}, out...)},
	}, nil
}

func metadataPath(work string) string { return filepath.Join(work, "metadata.json") }

// rootDir is the service's root directory inside dir: a directory that
// exists there, reached without leaving dir.
func rootDir(dir, rel string) (string, error) {
	missing := fmt.Errorf("root directory %q isn't in the repository", rel)
	clean := strings.Trim(filepath.ToSlash(rel), "/")
	if clean == "" {
		return dir, nil
	}
	if !filepath.IsLocal(clean) {
		return "", missing
	}
	root := filepath.Join(dir, filepath.FromSlash(clean))
	// Resolved, so a symlink can't take the root out of the repository.
	real, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", missing
	}
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	if r, err := filepath.Rel(base, real); err != nil || !filepath.IsLocal(r) && r != "." {
		return "", missing
	}
	if fi, err := os.Stat(real); err != nil || !fi.IsDir() {
		return "", missing
	}
	return root, nil
}
