package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/bigint/meridian/proto"
)

var testService = uuid.MustParse("0193f5a2-0000-7000-8000-000000000001")

// checkout is a work directory whose source holds files.
func checkout(t *testing.T, files ...string) string {
	t.Helper()
	work := t.TempDir()
	for _, name := range append(files, "README") {
		path := filepath.Join(sourceDir(work), name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return work
}

// flagged is each value step has after flag.
func flagged(step *Step, flag string) []string {
	var values []string
	for i, arg := range step.Args[:len(step.Args)-1] {
		if arg == flag {
			values = append(values, step.Args[i+1])
		}
	}
	return values
}

func TestPlanDockerfile(t *testing.T) {
	work := checkout(t, "apps/api/docker/api.Dockerfile")
	steps, err := planSteps(work, proto.BuildJob{
		Service:        testService,
		RootDir:        new("apps/api"),
		DockerfilePath: new("docker/api.Dockerfile"),
		BuildArgs:      map[string]string{"TOKEN": "hush", "PATH": "/evil"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 1 || steps[0].Name() != "buildctl build" {
		t.Fatalf("got %v, want one buildctl build", steps)
	}
	step := steps[0]
	root := filepath.Join(sourceDir(work), "apps/api")
	if got, want := flagged(step, "--local"), []string{"context=" + root, "dockerfile=" + filepath.Join(root, "docker")}; !slices.Equal(got, want) {
		t.Errorf("--local: got %v, want %v", got, want)
	}
	for _, want := range []string{"filename=api.Dockerfile", "build-arg:TOKEN=hush", "build-arg:PATH=/evil"} {
		if !slices.Contains(flagged(step, "--opt"), want) {
			t.Errorf("--opt: got %v, want %s", flagged(step, "--opt"), want)
		}
	}
	if got, want := flagged(step, "--secret"), []string{"id=PATH,env=MERIDIAN_SECRET_PATH", "id=TOKEN,env=MERIDIAN_SECRET_TOKEN"}; !slices.Equal(got, want) {
		t.Errorf("--secret: got %v, want %v", got, want)
	}
	if want := []string{"MERIDIAN_SECRET_PATH=/evil", "MERIDIAN_SECRET_TOKEN=hush"}; !slices.Equal(step.Env, want) {
		t.Errorf("env: got %v, want %v", step.Env, want)
	}
	if shown := step.String(); strings.Contains(shown, "hush") || strings.Contains(shown, "/evil") {
		t.Errorf("the log shows a value: %s", shown)
	}
}

func TestPlanDockerfileCacheMountsAreTheServices(t *testing.T) {
	steps, err := planSteps(checkout(t, "Dockerfile"), proto.BuildJob{
		Service:   testService,
		BuildArgs: map[string]string{"BUILDKIT_CACHE_MOUNT_NS": "another-service"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var namespaces []string
	for _, opt := range flagged(steps[0], "--opt") {
		if name, ok := strings.CutPrefix(opt, "build-arg:BUILDKIT_CACHE_MOUNT_NS="); ok {
			namespaces = append(namespaces, name)
		}
	}
	if want := []string{testService.String()}; !slices.Equal(namespaces, want) {
		t.Errorf("got %v, want %v alone", namespaces, want)
	}
}

func TestPlanRailpack(t *testing.T) {
	work := checkout(t, "package.json")
	job := proto.BuildJob{
		Service:      testService,
		BuildCommand: new("pnpm build"),
		StartCommand: new("node ."),
		BuildArgs:    map[string]string{"TOKEN": "hush", proto.DeploymentIDArg: "one"},
	}
	steps, err := planSteps(work, job)
	if err != nil {
		t.Fatal(err)
	}
	if len(steps) != 2 || steps[0].Name() != "railpack prepare" || steps[1].Name() != "buildctl build" {
		t.Fatalf("got %v, want railpack prepare, then buildctl build", steps)
	}
	if steps[0].Args[1] != sourceDir(work) {
		t.Errorf("railpack prepares %s", steps[0].Args[1])
	}
	if got, want := flagged(steps[0], "--env"), []string{proto.DeploymentIDArg + "=one", "TOKEN=hush"}; !slices.Equal(got, want) {
		t.Errorf("--env: got %v, want %v", got, want)
	}
	if got := flagged(steps[0], "--build-cmd"); !slices.Equal(got, []string{"pnpm build"}) {
		t.Errorf("--build-cmd: got %v", got)
	}
	if got := flagged(steps[0], "--start-cmd"); !slices.Equal(got, []string{"node ."}) {
		t.Errorf("--start-cmd: got %v", got)
	}
	opts := flagged(steps[1], "--opt")
	for _, want := range []string{"source=" + railpackFrontend, "build-arg:cache-key=" + testService.String(), "build-arg:secrets-hash=" + secretsHash(job)} {
		if !slices.Contains(opts, want) {
			t.Errorf("--opt: got %v, want %s", opts, want)
		}
	}
	for _, step := range steps {
		if shown := step.String(); strings.Contains(shown, "hush") {
			t.Errorf("the log shows a value: %s", shown)
		}
	}
}

func TestSecretsHash(t *testing.T) {
	hash := func(args map[string]string) string { return secretsHash(proto.BuildJob{BuildArgs: args}) }
	base := hash(map[string]string{"A": "1", proto.DeploymentIDArg: "one"})
	if base != hash(map[string]string{"A": "1", proto.DeploymentIDArg: "two"}) {
		t.Error("a redeploy with the same variables misses the cache")
	}
	if base == hash(map[string]string{"A": "2", proto.DeploymentIDArg: "one"}) {
		t.Error("a changed variable reuses the cache")
	}
}

func TestPlanStaysInTheCheckout(t *testing.T) {
	work := checkout(t, "Dockerfile", "app/Dockerfile")
	if err := os.WriteFile(filepath.Join(work, "Dockerfile"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(work, filepath.Join(sourceDir(work), "out")); err != nil {
		t.Fatal(err)
	}
	for name, job := range map[string]proto.BuildJob{
		"root above":              {RootDir: new("..")},
		"root through a link":     {RootDir: new("out")},
		"root missing":            {RootDir: new("missing")},
		"root is a file":          {RootDir: new("Dockerfile")},
		"Dockerfile above":        {DockerfilePath: new("../Dockerfile")},
		"Dockerfile above root":   {RootDir: new("app"), DockerfilePath: new("../Dockerfile")},
		"Dockerfile by a link":    {DockerfilePath: new("out/Dockerfile")},
		"Dockerfile is a folder":  {DockerfilePath: new("app")},
		"Dockerfile isn't in src": {DockerfilePath: new("missing")},
	} {
		if steps, err := planSteps(work, job); err == nil {
			t.Errorf("%s: got %v, want it refused", name, steps)
		}
	}
}
