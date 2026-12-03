package build

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/bigint/meridian/kaji/nodeapi"
)

func repo(t *testing.T, files ...string) (work, src string) {
	t.Helper()
	work = t.TempDir()
	src = filepath.Join(work, "src")
	if err := os.MkdirAll(src, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		p := filepath.Join(src, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return work, src
}

const image = "10.210.0.2:5000/1-5:d42"

func output(work string) []string {
	return []string{
		"--output", "type=image,name=" + image + ",push=true,registry.insecure=true",
		"--metadata-file", filepath.Join(work, "metadata.json"),
	}
}

func TestPlanBuilder(t *testing.T) {
	t.Run("dockerfile", func(t *testing.T) {
		work, src := repo(t, "Dockerfile", "main.go")
		cmds, err := Plan(src, nodeapi.BuildJob{ID: 42, Image: image, StartCommand: "./app"})
		if err != nil {
			t.Fatal(err)
		}
		want := []Cmd{{Name: "buildctl", Args: slices.Concat([]string{"build",
			"--frontend", "dockerfile.v0",
			"--local", "context=" + src,
			"--local", "dockerfile=" + src,
		}, output(work))}}
		assertCmds(t, cmds, want)
	})

	t.Run("railpack", func(t *testing.T) {
		work, src := repo(t, "package.json", "index.js")
		cmds, err := Plan(src, nodeapi.BuildJob{ID: 42, Image: image})
		if err != nil {
			t.Fatal(err)
		}
		plan := filepath.Join(work, "plan")
		want := []Cmd{
			{Name: "railpack", Args: []string{"prepare", src, "--plan-out", filepath.Join(plan, "railpack-plan.json")}},
			{Name: "buildctl", Args: slices.Concat([]string{"build",
				"--frontend", "gateway.v0",
				"--opt", "source=" + RailpackFrontend,
				"--local", "context=" + src,
				"--local", "dockerfile=" + plan,
				"--opt", "filename=railpack-plan.json",
			}, output(work))},
		}
		assertCmds(t, cmds, want)
	})

	t.Run("root directory", func(t *testing.T) {
		work, src := repo(t, "README.md", "web/Dockerfile")
		cmds, err := Plan(src, nodeapi.BuildJob{ID: 42, Image: image, RootDir: "/web/"})
		if err != nil {
			t.Fatal(err)
		}
		root := filepath.Join(src, "web")
		want := []Cmd{{Name: "buildctl", Args: slices.Concat([]string{"build",
			"--frontend", "dockerfile.v0",
			"--local", "context=" + root,
			"--local", "dockerfile=" + root,
		}, output(work))}}
		assertCmds(t, cmds, want)
	})

	t.Run("missing root directory", func(t *testing.T) {
		for _, dir := range []string{"api", "../src", "README.md"} {
			_, src := repo(t, "README.md", "web/Dockerfile")
			_, err := Plan(src, nodeapi.BuildJob{ID: 42, Image: image, RootDir: dir})
			if want := `root directory "` + dir + `" isn't in the repository`; err == nil || err.Error() != want {
				t.Errorf("RootDir %q: err = %v, want %s", dir, err, want)
			}
		}
	})

	t.Run("custom commands go to railpack", func(t *testing.T) {
		work, src := repo(t, "package.json")
		cmds, err := Plan(src, nodeapi.BuildJob{ID: 42, Image: image, BuildCommand: "npm run build", StartCommand: "npm start"})
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"prepare", src, "--plan-out", filepath.Join(work, "plan", "railpack-plan.json"),
			"--build-cmd", "npm run build", "--start-cmd", "npm start"}
		if len(cmds) != 2 || cmds[0].Name != "railpack" || !slices.Equal(cmds[0].Args, want) {
			t.Fatalf("railpack = %+v, want %v", cmds[0], want)
		}
	})
}

func assertCmds(t *testing.T, got, want []Cmd) {
	t.Helper()
	if !slices.EqualFunc(got, want, func(a, b Cmd) bool { return a.Name == b.Name && slices.Equal(a.Args, b.Args) }) {
		t.Fatalf("commands:\n got %+v\nwant %+v", got, want)
	}
}
