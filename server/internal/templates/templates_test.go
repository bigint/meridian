package templates

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bigint/meridian/kaji/appconfig"
	"go.yaml.in/yaml/v3"
)

func appVars(http string) map[string]string {
	return map[string]string{
		"app": "shop", "description": "Shop, a Rails app", "kind": "rails",
		"source_repo": "acme/shop", "image": "ghcr.io/acme/shop",
		"registry": "ghcr.io", "registry_username": "acme", "port": "3000",
		"hosts": "[web-1.example.com]", "http": http, "env": "", "build": "",
	}
}

const railsEnv = "env:\n  secret: [SECRET_KEY_BASE]\n"

const httpBlock = "    http:\n" +
	"      hosts: [shop.example.com]\n" +
	"      log_request_headers: [Cf-Connecting-Ip, Cf-Ipcountry, Cf-Ray]\n"

func load(t *testing.T, name, text string) *appconfig.Config {
	t.Helper()
	if strings.Contains(text, "Meridian fills these in") || strings.Contains(text, "Variables") {
		t.Errorf("%s keeps the template's notes on its variables:\n%s", name, text)
	}
	cfg, err := appconfig.Load(map[string]string{name: text}, name, "")
	if err != nil {
		t.Fatalf("%s: %v\n%s", name, err, text)
	}
	return cfg
}

func TestTemplatesLoad(t *testing.T) {
	t.Run("app without hostnames", func(t *testing.T) {
		cfg := load(t, "config/shop.yml", Render("kaji/app.yml", appVars("")))
		if cfg.App != "shop" || cfg.Labels["meridian.kind"] != "rails" || cfg.Labels["meridian.source"] != "acme/shop" {
			t.Fatalf("unexpected config: %+v", cfg)
		}
		if cfg.Registry.Password != "REGISTRY_PASSWORD" {
			t.Fatalf("registry password = %q", cfg.Registry.Password)
		}
	})

	t.Run("app with hostnames, tunnel headers and Rails env", func(t *testing.T) {
		v := appVars(httpBlock)
		v["env"] = railsEnv
		text := Render("kaji/app.yml", v)
		cfg := load(t, "config/shop.yml", text)
		if len(cfg.Env.Secret) != 1 || cfg.Env.Secret[0] != "SECRET_KEY_BASE" {
			t.Fatalf("env secret = %v", cfg.Env.Secret)
		}
		if !strings.Contains(text, "shop.example.com") {
			t.Fatal("hostname missing")
		}
	})

	t.Run("app with a destination overlay", func(t *testing.T) {
		v := appVars("")
		v["hosts"] = "[]"
		base := Render("kaji/app.yml", v)
		overlay := "servers:\n  web:\n    hosts: [web-2.example.com]\n    http:\n      hosts: [shop.example.com]\n"
		files := map[string]string{"config/shop.yml": base, "config/shop.production.yml": overlay}
		if _, err := appconfig.Load(files, "config/shop.yml", ""); err == nil {
			t.Fatal("a base with no hosts loaded without its overlay")
		}
		cfg, err := appconfig.Load(files, "config/shop.yml", "production")
		if err != nil {
			t.Fatal(err)
		}
		if got := cfg.Hostnames(); len(got) != 1 || got[0] != "shop.example.com" {
			t.Fatalf("hostnames = %v", got)
		}
	})

	t.Run("edge", func(t *testing.T) {
		acc := ""
		for _, h := range []string{"web-1.example.com", "web-2.example.com"} {
			label := strings.SplitN(h, ".", 2)[0]
			acc += "  cloudflared-" + label + ":\n" +
				"    image: cloudflare/cloudflared:2026.11.2\n" +
				"    hosts: [" + h + "]\n" +
				"    cmd: [tunnel, --no-autoupdate, run]\n" +
				"    env: {secret: [TUNNEL_TOKEN:TUNNEL_TOKEN_EDGE]}\n"
		}
		text := Render("kaji/edge.yml", map[string]string{
			"app": "edge", "tunnel": "edge", "secret": "TUNNEL_TOKEN_EDGE", "accessories": acc,
		})
		cfg := load(t, "config/edge.yml", text)
		if len(cfg.Accessories) != 2 {
			t.Fatalf("accessories = %d", len(cfg.Accessories))
		}
	})

	t.Run("agent", func(t *testing.T) {
		text := Render("kaji/agent.yml", map[string]string{
			"meridian_url": "https://meridian.example.com", "agent_version": "v0.1.0",
			"hosts": "[web-1.example.com, web-2.example.com]",
		})
		cfg := load(t, "config/meridian-agent.yml", text)
		if cfg.App != "meridian-agent" || len(cfg.Accessories) != 2 {
			t.Fatalf("unexpected config: %+v", cfg)
		}
	})
}

func TestWorkflowRunsKaji(t *testing.T) {
	for _, tc := range []struct{ version, url string }{
		{"v0.3.0", "https://github.com/bigint/meridian/releases/download/$KAJI_VERSION"},
		{"latest", "https://github.com/bigint/meridian/releases/latest/download"},
	} {
		text := Render("github/meridian-deploy.yml", map[string]string{"branch": "main", "kaji_version": tc.version})
		var doc struct {
			On struct {
				Push struct{ Branches []string } `yaml:"push"`
			} `yaml:"on"`
			Jobs map[string]struct {
				Steps []struct {
					Name string            `yaml:"name"`
					Env  map[string]string `yaml:"env"`
					Run  string            `yaml:"run"`
				} `yaml:"steps"`
			} `yaml:"jobs"`
		}
		if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
			t.Fatalf("%s: not YAML: %v", tc.version, err)
		}
		if got := doc.On.Push.Branches; len(got) != 1 || got[0] != "main" {
			t.Errorf("%s: push branches = %v", tc.version, got)
		}
		lower := strings.ToLower(text)
		for _, banned := range []string{"kamal", "ruby", "ssh-agent", "--skip-push"} {
			if strings.Contains(lower, banned) {
				t.Errorf("%s: the workflow mentions %q", tc.version, banned)
			}
		}
		job, ok := doc.Jobs["kaji"]
		if !ok {
			t.Fatalf("%s: no kaji job in %v", tc.version, doc.Jobs)
		}
		var install, deploy string
		var deployEnv map[string]string
		for _, s := range job.Steps {
			if s.Env["KAJI_VERSION"] != "" {
				install = s.Run
				if s.Env["KAJI_VERSION"] != tc.version {
					t.Errorf("%s: KAJI_VERSION = %q", tc.version, s.Env["KAJI_VERSION"])
				}
			}
			if strings.Contains(s.Run, "kaji deploy") {
				deploy, deployEnv = s.Run, s.Env
			}
		}
		for _, want := range []string{tc.url, "kaji-linux-$arch", "checksums.txt", "sha256sum -c", "command -v kaji", `[ "$KAJI_VERSION" = latest ]`, `"$(kaji version`} {
			if !strings.Contains(install, want) {
				t.Errorf("%s: the install step lacks %q:\n%s", tc.version, want, install)
			}
		}
		if !strings.Contains(deploy, `kaji deploy -c "$DEPLOY_CONFIG" ${DEPLOY_DESTINATION:+-d "$DEPLOY_DESTINATION"} --version "$DEPLOY_VERSION"`) {
			t.Errorf("%s: deploy step = %q", tc.version, deploy)
		}
		if deployEnv["KAJI_SSH_KEY"] != "${{ secrets.KAJI_SSH_KEY }}" {
			t.Errorf("%s: deploy env = %v", tc.version, deployEnv)
		}
	}
}

// Every Kaji template documents its variables, and the notes never ship.
func TestNotesAreDropped(t *testing.T) {
	for _, name := range []string{"kaji/app.yml", "kaji/edge.yml", "kaji/agent.yml"} {
		b, err := files.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "# Variables (Meridian fills these in):") {
			t.Errorf("%s has no notes to drop", name)
		}
		if text := Read(name); strings.Contains(text, "Meridian fills these in") || strings.Contains(text, "\n#\n#\n") {
			t.Errorf("%s:\n%s", name, text)
		}
	}
}

// installStep is the workflow's Install Kaji script.
func installStep(t *testing.T, version string) string {
	t.Helper()
	var doc struct {
		Jobs map[string]struct {
			Steps []struct {
				Name string `yaml:"name"`
				Run  string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"jobs"`
	}
	text := Render("github/meridian-deploy.yml", map[string]string{"branch": "main", "kaji_version": version})
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		t.Fatal(err)
	}
	for _, s := range doc.Jobs["kaji"].Steps {
		if s.Name == "Install Kaji" {
			return s.Run
		}
	}
	t.Fatal("no Install Kaji step")
	return ""
}

// The Install Kaji step uses a kaji already on PATH, such as the lab
// runner's, when the workflow wants latest or that very version; otherwise
// it downloads one.
func TestWorkflowUsesKajiOnPath(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	for _, tc := range []struct {
		name, want, onPath string
		download           bool
	}{
		{"latest with kaji on PATH", "latest", "dev", false},
		{"the same version on PATH", "v0.3.0", "v0.3.0", false},
		{"another version on PATH", "v0.3.0", "v0.2.0", true},
		{"no kaji on PATH", "v0.3.0", "", true},
		{"latest without kaji", "latest", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			bin := filepath.Join(dir, "bin")
			if err := os.Mkdir(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			write := func(name, body string) {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if tc.onPath != "" {
				write("kaji", "[ \"$1\" = version ] && echo "+tc.onPath+"\n")
			}
			// A download fails here, after leaving a mark.
			write("curl", "touch "+filepath.Join(dir, "downloaded")+"\nexit 22\n")
			cmd := exec.Command(bash, "-c", installStep(t, tc.want))
			cmd.Env = []string{
				"PATH=" + bin + ":/usr/bin:/bin",
				"KAJI_VERSION=" + tc.want,
				"RUNNER_ARCH=X64",
				"RUNNER_TEMP=" + dir,
				"GITHUB_PATH=" + filepath.Join(dir, "github_path"),
			}
			out, err := cmd.CombinedOutput()
			_, statErr := os.Stat(filepath.Join(dir, "downloaded"))
			downloaded := statErr == nil
			if downloaded != tc.download {
				t.Fatalf("downloaded = %v, want %v\n%s", downloaded, tc.download, out)
			}
			if !tc.download {
				if err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
				if !strings.Contains(string(out), "Using kaji "+tc.onPath+" from "+filepath.Join(bin, "kaji")) {
					t.Errorf("no log of the Kaji it uses:\n%s", out)
				}
			}
		})
	}
}
