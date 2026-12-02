package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repo makes a temp repository with the given files and chdirs into it.
func repo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(dir)
	return dir
}

func do(args ...string) (code int, stdout, stderr string) {
	var o, e bytes.Buffer
	code = run(args, &o, &e, func(string) string { return "" })
	return code, o.String(), e.String()
}

const good = "app: shop\nimage: ghcr.io/acme/shop\nservers:\n  web:\n    hosts: [h.example.com]\n"

func TestCheckReportsLine(t *testing.T) {
	repo(t, map[string]string{"config/shop.yml": "app: shop\nimage: ghcr.io/acme/shop\nimagez: x\nservers:\n  web:\n    hosts: [h]\n"})
	code, _, stderr := do("check", "-c", "config/shop.yml")
	if code != 2 || !strings.Contains(stderr, "kaji: config/shop.yml:3: unknown key \"imagez\"") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestCheckOK(t *testing.T) {
	repo(t, map[string]string{"config/shop.yml": good})
	code, stdout, stderr := do("check", "-c", "config/shop.yml")
	if code != 0 || stdout != "ok\n" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestCheckFromSubdirectory(t *testing.T) {
	dir := repo(t, map[string]string{"config/shop.yml": good, "sub/x": ""})
	t.Chdir(filepath.Join(dir, "sub"))
	if code, _, stderr := do("check", "-c", "config/shop.yml"); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestCheckDestination(t *testing.T) {
	repo(t, map[string]string{
		"config/shop.yml":            good,
		"config/shop.production.yml": "image: ghcr.io/acme/other\n",
	})
	if code, _, stderr := do("check", "-c", "config/shop.yml", "-d", "production"); code != 0 {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	code, _, stderr := do("check", "-c", "config/shop.yml", "-d", "staging")
	if code != 2 || !strings.Contains(stderr, "shop.staging.yml") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestNoRepo(t *testing.T) {
	t.Chdir(t.TempDir())
	code, _, stderr := do("check", "-c", "config/shop.yml")
	if code != 2 || !strings.Contains(stderr, "repository") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestDeployRequiresVersion(t *testing.T) {
	repo(t, map[string]string{"config/shop.yml": good})
	for _, args := range [][]string{
		{"deploy", "-c", "config/shop.yml"},
		{"deploy", "-c", "config/shop.yml", "--version", "bad version"},
		{"deploy", "-c", "config/shop.yml", "--version", "-x"},
	} {
		if code, _, stderr := do(args...); code != 2 || !strings.Contains(stderr, "version") {
			t.Errorf("%v: code=%d stderr=%q", args, code, stderr)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	repo(t, nil)
	for _, args := range [][]string{
		{},
		{"nope"},
		{"check"},
		{"deploy", "--version", "1"},
		{"accessory", "up", "-c", "x.yml"},
		{"accessory", "sideways", "db", "-c", "x.yml"},
		{"torii", "-c", "x.yml"},
		{"lock", "-c", "x.yml"},
		{"import"},
		{"deploy", "--bogus"},
	} {
		if code, _, stderr := do(args...); code != 2 || !strings.Contains(stderr, "kaji") {
			t.Errorf("%v: code=%d stderr=%q", args, code, stderr)
		}
	}
}

func TestVersion(t *testing.T) {
	code, stdout, _ := do("version")
	if code != 0 || stdout != "dev\n" {
		t.Fatalf("code=%d stdout=%q", code, stdout)
	}
}

func TestImportToStdoutAndFile(t *testing.T) {
	dir := repo(t, map[string]string{"deploy.yml": "service: shop\nimage: ghcr.io/acme/shop\nservers: [1.1.1.1]\naliases:\n  a: b\n"})
	code, stdout, stderr := do("import", "deploy.yml")
	if code != 0 || !strings.Contains(stdout, "app: shop") || !strings.Contains(stderr, "kaji: import: aliases") {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	out := filepath.Join(dir, "out.yml")
	code, stdout, _ = do("import", "deploy.yml", "-o", out)
	body, err := os.ReadFile(out)
	if code != 0 || stdout != "" || err != nil || !strings.Contains(string(body), "app: shop") {
		t.Fatalf("code=%d stdout=%q err=%v", code, stdout, err)
	}
}

func TestImportBadYAML(t *testing.T) {
	repo(t, map[string]string{"deploy.yml": "<% if x %>\nservice: a\n<% end %>\n"})
	code, _, stderr := do("import", "deploy.yml")
	if code != 2 || !strings.Contains(stderr, "ERB") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestDefaultHolder(t *testing.T) {
	get := func(k string) string {
		if k == "GITHUB_RUN_ID" {
			return "42"
		}
		return ""
	}
	if h := defaultHolder(get); h != "github-run-42" {
		t.Errorf("holder = %q", h)
	}
	if h := defaultHolder(func(string) string { return "" }); !strings.Contains(h, "@") {
		t.Errorf("holder = %q", h)
	}
}

func TestOptionsSetDefaultHolder(t *testing.T) {
	var tg target
	get := func(k string) string {
		if k == "GITHUB_RUN_ID" {
			return "42"
		}
		return ""
	}
	o := tg.options(nil, "", "img", io.Discard, io.Discard, get)
	if o.Holder != "github-run-42" {
		t.Fatalf("holder = %q", o.Holder)
	}
}

func TestDeployRefusesAccessoriesOnly(t *testing.T) {
	repo(t, map[string]string{"config/edge.yml": "app: edge\naccessories:\n  tunnel:\n    image: cloudflare/cloudflared:2025.1.0\n    hosts: [h.example.com]\n"})
	code, _, stderr := do("deploy", "-c", "config/edge.yml", "--version", "v1")
	if code != 1 || !strings.Contains(stderr, "only accessories: use kaji accessory up") {
		t.Errorf("code=%d stderr=%q", code, stderr)
	}
}

// A build from source has no Torii image of its own version, so the lab
// names one in KAJI_TORII_IMAGE; --torii-image still wins.
func TestToriiImageDefault(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == "KAJI_TORII_IMAGE" {
				return v
			}
			return ""
		}
	}
	for _, tc := range []struct{ flag, env, want string }{
		{"", "", toriiRepo + ":" + version},
		{"", "open-registry:5000/meridian-torii:lab", "open-registry:5000/meridian-torii:lab"},
		{"x/torii:1", "open-registry:5000/meridian-torii:lab", "x/torii:1"},
	} {
		if got := toriiImageFor(tc.flag, env(tc.env)); got != tc.want {
			t.Errorf("flag %q env %q: %q, want %q", tc.flag, tc.env, got, tc.want)
		}
	}
}

func runEnv(env map[string]string, args ...string) (int, string) {
	var o, e bytes.Buffer
	code := run(args, &o, &e, func(k string) string { return env[k] })
	return code, e.String()
}

func TestNodeCommandNeedsURLAndToken(t *testing.T) {
	code, stderr := runEnv(nil, "node")
	if code != 2 || !strings.Contains(stderr, "MERIDIAN_URL") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	code, stderr = runEnv(map[string]string{"MERIDIAN_URL": "https://m.example"}, "node")
	if code != 2 || !strings.Contains(stderr, "MERIDIAN_TOKEN") {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
}

func TestNodeCommandRejectsBadInterval(t *testing.T) {
	env := map[string]string{"MERIDIAN_URL": "https://m.example", "MERIDIAN_TOKEN": "t"}
	for _, iv := range []string{"0s", "-5s"} {
		if code, stderr := runEnv(env, "node", "--interval", iv); code != 2 || !strings.Contains(stderr, "interval") {
			t.Fatalf("%s: code=%d stderr=%q", iv, code, stderr)
		}
	}
}
