package service

import (
	"strings"
	"testing"
)

func TestDefaults(t *testing.T) {
	s := Defaults("repo")
	if s.Port != 8080 || s.Restart != (Restart{"on-failure", 10}) || !s.AutoDeploy || s.Source.Kind != "repo" {
		t.Fatalf("defaults = %+v", s)
	}
}

func TestValidate(t *testing.T) {
	repo := func(edit func(*Settings)) Settings {
		s := Defaults("repo")
		s.Source.Repo, s.Source.Branch = "acme/shop", "main"
		edit(&s)
		return s
	}
	image := func(ref string) Settings {
		s := Defaults("image")
		s.Source.Image = ref
		return s
	}
	cases := []struct {
		name string
		s    Settings
		want string // "" means valid
	}{
		{"a full repo source", repo(func(*Settings) {}), ""},
		{"no branch", repo(func(s *Settings) { s.Source.Branch = "" }), "branch is required"},
		{"no repo", repo(func(s *Settings) { s.Source.Repo = "" }), "repository is required"},
		{"a repo that isn't owner/name", repo(func(s *Settings) { s.Source.Repo = "shop" }), "owner/name"},
		{"root dir leaves", repo(func(s *Settings) { s.Source.RootDir = "../x" }), "root directory can't leave the repository"},
		{"root dir leaves midway", repo(func(s *Settings) { s.Source.RootDir = "a/../../x" }), "root directory can't leave the repository"},
		{"root dir with a leading slash", repo(func(s *Settings) { s.Source.RootDir = "/app" }), "root directory"},
		{"a nested root dir", repo(func(s *Settings) { s.Source.RootDir = "apps/web" }), ""},
		{"port 0", repo(func(s *Settings) { s.Port = 0 }), "port"},
		{"port 70000", repo(func(s *Settings) { s.Port = 70000 }), "port"},
		{"a health path without a slash", repo(func(s *Settings) { s.HealthPath = "up" }), "health check path"},
		{"an unknown restart policy", repo(func(s *Settings) { s.Restart.Policy = "sometimes" }), "restart policy"},
		{"negative retries", repo(func(s *Settings) { s.Restart.MaxRetries = -1 }), "retries"},
		{"an unknown source", Settings{Source: Source{Kind: "zip"}, Port: 8080, Restart: Restart{"no", 0}}, "source"},
		{"an image with a tag", image("ghcr.io/acme/shop:v1"), ""},
		{"an image with a digest", image("ghcr.io/acme/shop@sha256:" + strings.Repeat("a", 64)), ""},
		{"an image with a registry port and no tag", image("localhost:5000/shop"), "image needs a tag"},
		{"an image without a tag", image("ghcr.io/acme/shop"), "image needs a tag"},
		{"no image", image(""), "image is required"},
	}
	for _, c := range cases {
		err := c.s.Validate()
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: err = %v, want %q", c.name, err, c.want)
		}
	}
}

func TestNeedsBuild(t *testing.T) {
	old := Defaults("repo")
	old.Source.Repo, old.Source.Branch = "acme/shop", "main"
	health := old
	health.HealthPath = "/up"
	if NeedsBuild(old, health) {
		t.Error("a new health path needs no build")
	}
	root := old
	root.Source.RootDir = "web"
	if !NeedsBuild(old, root) {
		t.Error("a new root directory needs a build")
	}
	start := old
	start.StartCommand = "bin/start"
	if !NeedsBuild(old, start) {
		t.Error("a new start command needs a build")
	}
}

func TestNames(t *testing.T) {
	for name, ok := range map[string]bool{"web": true, "api-2": true, "": false, "Web": false, "2web": false, "a_b": false, strings.Repeat("a", 32): false, strings.Repeat("a", 31): true} {
		if ValidName(name) != ok {
			t.Errorf("ValidName(%q) = %v", name, !ok)
		}
	}
}
