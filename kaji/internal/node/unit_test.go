package node

import (
	"slices"
	"testing"

	"github.com/bigint/meridian/kaji/nodeapi"
)

func TestConfigForUnit(t *testing.T) {
	u := nodeapi.Unit{
		Key:        "svc-5-0",
		Service:    5,
		Deployment: 42,
		Image:      "10.210.0.2:5000/1-5:d42",
		Command:    []string{"sh", "-c", "node server.js"},
		Env:        map[string]string{"PORT": "8080", "MERIDIAN_SERVICE_NAME": "web"},
		Port:       8080,
		Restart:    nodeapi.Restart{Policy: "on-failure", MaxRetries: 10},
	}
	cfg, version, digest := configFor(u)
	if digest != "" {
		t.Errorf("digest = %q for an image with none", digest)
	}
	if cfg.App != "svc-5" || cfg.Image != "10.210.0.2:5000/1-5" || version != "d42" {
		t.Fatalf("app %q image %q version %q", cfg.App, cfg.Image, version)
	}
	if len(cfg.Roles) != 1 {
		t.Fatalf("roles = %+v", cfg.Roles)
	}
	r := cfg.Roles[0]
	if r.Name != "web" || !slices.Equal(r.Hosts, []string{"local"}) || r.Port != 8080 {
		t.Errorf("role = %+v", r)
	}
	if r.Restart != "on-failure:10" {
		t.Errorf("restart = %q, want on-failure:10", r.Restart)
	}
	if r.HTTP != nil {
		t.Errorf("HTTP = %+v with no domains", r.HTTP)
	}
	if !slices.Equal(r.Cmd, u.Command) {
		t.Errorf("cmd = %v", r.Cmd)
	}
	if r.Env.Clear["MERIDIAN_SERVICE_NAME"] != "web" || r.Env.Clear["PORT"] != "8080" {
		t.Errorf("env = %v", r.Env.Clear)
	}

	u.Domains = []string{"web-shop-1a2b.203-0-113-7.sslip.io"}
	u.HealthPath = "/healthz"
	u.Restart = nodeapi.Restart{Policy: "always"}
	cfg, _, _ = configFor(u)
	r = cfg.Roles[0]
	if r.HTTP == nil || !slices.Equal(r.HTTP.Hosts, u.Domains) || !r.HTTP.TLS || r.HTTP.HealthPath != "/healthz" || r.HTTP.HealthTimeout <= 0 {
		t.Errorf("HTTP = %+v", r.HTTP)
	}
	if r.Restart != "always" {
		t.Errorf("restart = %q", r.Restart)
	}
}

func TestSplitImage(t *testing.T) {
	for _, c := range []struct{ in, repo, tag, digest string }{
		{"10.210.0.2:5000/1-5:d42", "10.210.0.2:5000/1-5", "d42", ""},
		{"10.210.0.2:5000/1-5:d42@sha256:abc", "10.210.0.2:5000/1-5", "d42", "sha256:abc"},
		{"nginx", "nginx", "latest", ""},
		{"nginx@sha256:abc", "nginx", "latest", "sha256:abc"},
		{"localhost:5000/nginx", "localhost:5000/nginx", "latest", ""},
		{"ghcr.io/acme/app:1.2.3", "ghcr.io/acme/app", "1.2.3", ""},
	} {
		repo, tag, digest := splitImage(c.in)
		if repo != c.repo || tag != c.tag || digest != c.digest {
			t.Errorf("splitImage(%q) = %q, %q, %q; want %q, %q, %q", c.in, repo, tag, digest, c.repo, c.tag, c.digest)
		}
	}
}

func TestDockerRestart(t *testing.T) {
	for _, c := range []struct {
		in   nodeapi.Restart
		want string
	}{
		{nodeapi.Restart{Policy: "on-failure", MaxRetries: 10}, "on-failure:10"},
		{nodeapi.Restart{Policy: "on-failure"}, "on-failure"},
		{nodeapi.Restart{Policy: "no", MaxRetries: 3}, "no"},
		{nodeapi.Restart{Policy: "always"}, "always"},
		{nodeapi.Restart{}, ""},
	} {
		if got := dockerRestart(c.in); got != c.want {
			t.Errorf("dockerRestart(%+v) = %q, want %q", c.in, got, c.want)
		}
	}
}
