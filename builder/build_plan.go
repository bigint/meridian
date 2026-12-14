package main

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/bigint/meridian/proto"
)

// railpackFrontend must match the `railpack` binary in meridian-builder's image.
const railpackFrontend = "ghcr.io/railwayapp/railpack-frontend:v0.46.1@sha256:b496b103f716c43992c61bb525411f505942136811c336b30329421a038a59ef"

const (
	buildArgPrefix  = "build-arg:"
	railpackEnvFlag = "--env"
	secretEnvPrefix = "MERIDIAN_SECRET_"
)

func sourceDir(work string) string {
	return filepath.Join(work, "src")
}

func planDir(work string) string {
	return filepath.Join(work, "plan")
}

func imageDir(work string) string {
	return filepath.Join(work, "image")
}

// Step is a command a build runs. Its arguments may hold secrets: String hides their values.
type Step struct {
	Program string
	Args    []string
	Env     []StepEnv
}

type StepEnv struct {
	Name  string
	Value string
}

// addSecrets mounts each build arg as a secret, under names of its own, so no variable can replace
// one `buildctl` reads, such as `PATH`.
func (s *Step) addSecrets(job proto.BuildJob) {
	for _, name := range argNames(job) {
		env := secretEnvPrefix + name
		s.Args = append(s.Args, "--secret", fmt.Sprintf("id=%s,env=%s", name, env))
		s.Env = append(s.Env, StepEnv{Name: env, Value: job.BuildArgs[name]})
	}
}

// Name is the program and its first argument, such as `buildctl build`.
func (s *Step) Name() string {
	if len(s.Args) == 0 {
		return s.Program
	}
	return s.Program + " " + s.Args[0]
}

// String is the command line with the values of build args and Railpack's variables hidden.
func (s *Step) String() string {
	var text strings.Builder
	text.WriteString(s.Program)
	afterEnv := false
	for _, arg := range s.Args {
		shown := " " + arg
		if afterEnv {
			if name, _, ok := strings.Cut(arg, "="); ok {
				shown = " " + name + "=…"
			}
		} else if rest, ok := strings.CutPrefix(arg, buildArgPrefix); ok {
			if name, _, ok := strings.Cut(rest, "="); ok {
				shown = " " + buildArgPrefix + name + "=…"
			}
		}
		text.WriteString(shown)
		afterEnv = arg == railpackEnvFlag
	}
	return text.String()
}

// argNames is the job's build arg names in order.
func argNames(job proto.BuildJob) []string {
	return slices.Sorted(maps.Keys(job.BuildArgs))
}

// planSteps is the steps that build the job's image from the checkout in work: BuildKit's
// Dockerfile frontend when there is a Dockerfile, else Railpack.
func planSteps(work string, job proto.BuildJob) ([]*Step, error) {
	root, err := rootDir(sourceDir(work), job.RootDir)
	if err != nil {
		return nil, err
	}
	output := []string{"--output", "type=oci,tar=false,dest=" + imageDir(work)}

	file, err := dockerfile(root, job.DockerfilePath)
	if err != nil {
		return nil, err
	}
	if file != "" {
		build := &Step{Program: "buildctl", Args: []string{
			"build",
			"--frontend", "dockerfile.v0",
			"--local", "context=" + root,
			"--local", "dockerfile=" + filepath.Dir(file),
			"--opt", "filename=" + filepath.Base(file),
		}}
		for _, name := range argNames(job) {
			build.Args = append(build.Args, "--opt", buildArgPrefix+name+"="+job.BuildArgs[name])
		}
		build.addSecrets(job)
		build.Args = append(build.Args, output...)
		return []*Step{build}, nil
	}

	plan := planDir(work)
	prepare := &Step{Program: "railpack", Args: []string{
		"prepare",
		root,
		"--plan-out", filepath.Join(plan, "railpack-plan.json"),
	}}
	if job.BuildCommand != nil {
		prepare.Args = append(prepare.Args, "--build-cmd", *job.BuildCommand)
	}
	if job.StartCommand != nil {
		prepare.Args = append(prepare.Args, "--start-cmd", *job.StartCommand)
	}
	// Railpack reads its own `RAILPACK_*` settings from these too, and mounts each as a secret.
	for _, name := range argNames(job) {
		prepare.Args = append(prepare.Args, railpackEnvFlag, name+"="+job.BuildArgs[name])
	}
	build := &Step{Program: "buildctl", Args: []string{
		"build",
		"--frontend", "gateway.v0",
		"--opt", "source=" + railpackFrontend,
		"--local", "context=" + root,
		"--local", "dockerfile=" + plan,
		"--opt", "filename=railpack-plan.json",
		"--opt", buildArgPrefix + "secrets-hash=" + secretsHash(job),
		"--opt", buildArgPrefix + "cache-key=" + job.Service.String(),
	}}
	build.addSecrets(job)
	build.Args = append(build.Args, output...)
	return []*Step{prepare, build}, nil
}

// secretsHash leaves out proto.PerDeploymentArgs, or every build, even a redeploy, would miss the
// cache.
func secretsHash(job proto.BuildJob) string {
	var text strings.Builder
	for _, name := range argNames(job) {
		if slices.Contains(proto.PerDeploymentArgs, name) {
			continue
		}
		// A name has no `=` and no variable holds a NUL, so no two sets hash alike.
		text.WriteString(name + "=" + job.BuildArgs[name] + "\x00")
	}
	return proto.SHA256Hex([]byte(text.String()))
}

// dockerfile is the Dockerfile to build with, "" for none: the one at relative under root, or
// root's `Dockerfile` when relative is empty.
func dockerfile(root string, relative *string) (string, error) {
	if relative == nil || strings.Trim(*relative, "/") == "" {
		file := filepath.Join(root, "Dockerfile")
		info, err := os.Stat(file)
		if err != nil || !info.Mode().IsRegular() {
			return "", nil
		}
		return file, nil
	}
	file, info, err := within(root, *relative)
	if err != nil {
		return "", err
	}
	if info == nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("Dockerfile %q isn't a file in the root directory", *relative)
	}
	return file, nil
}

// rootDir is the directory to build in: relative under src, or src when relative is empty.
func rootDir(src string, relative *string) (string, error) {
	if relative == nil || strings.Trim(*relative, "/") == "" {
		return src, nil
	}
	root, info, err := within(src, *relative)
	if err != nil {
		return "", err
	}
	if info == nil || !info.IsDir() {
		return "", fmt.Errorf("root directory %q isn't in the repository", *relative)
	}
	return root, nil
}

// within is relative under base, and what is there once links are followed: a nil FileInfo when
// nothing is, or when it climbs above base or a link leads out of it.
func within(base, relative string) (string, os.FileInfo, error) {
	clean := strings.Trim(relative, "/")
	if !filepath.IsLocal(clean) {
		return "", nil, nil
	}
	path := filepath.Join(base, clean)
	resolved, err := realPath(path)
	if err != nil {
		return "", nil, nil
	}
	realBase, err := realPath(base)
	if err != nil {
		return "", nil, fmt.Errorf("reading the checkout: %w", err)
	}
	if !isUnder(resolved, realBase) {
		return "", nil, nil
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", nil, nil
	}
	return path, info, nil
}
