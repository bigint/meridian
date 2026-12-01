package sync

import (
	"reflect"
	"testing"
)

// The cases Ruby's File.fnmatch?(glob, path, File::FNM_PATHNAME |
// File::FNM_EXTGLOB) answers, as Project::Syncable matched config globs.
func TestFnmatch(t *testing.T) {
	cases := []struct {
		glob, path string
		match      bool
	}{
		{"config/deploy*.yml", "config/deploy.staging.yml", true},
		{"config/deploy*.yml", "config/sub/deploy.yml", false},
		{"deploy/*", "deploy/web.yaml", true},
		{"deploy/*.yml", "deploy/a/web.yml", false},
		{"deploy/*/*.yml", "deploy/a/web.yml", true},
		{"deploy/**/*.yml", "deploy/web.yml", true},
		{"deploy/**/*.yml", "deploy/a/b/web.yml", true},
		{"**/deploy.yml", "deploy.yml", true},
		{"**/deploy.yml", "apps/shop/config/deploy.yml", true},
		{"deploy/**.yml", "deploy/a/web.yml", false},
		{"deploy/**", "deploy/a/web.yml", false},
		{"*.yml", "deploy/web.yml", false},
		{"deploy/{web,api}.yml", "deploy/api.yml", true},
		{"deploy/{web,api}.yml", "deploy/blog.yml", false},
		{"deploy/*.{yml,yaml}", "deploy/web.yaml", true},
		{"deploy/*.yml", "deploy/.hidden.yml", false},
		{"deploy/.*.yml", "deploy/.hidden.yml", true},
		{"**/*.yml", ".github/workflows/ci.yml", false},
		{"deploy/**/web.yml", "deploy/.a/web.yml", false},
		{"deploy/web.y?l", "deploy/web.yml", true},
		{"deploy/[wb]*.yml", "deploy/blog.yml", true},
		{"deploy/[!w]*.yml", "deploy/web.yml", false},
		{`deploy/we\b.yml`, "deploy/web.yml", true},
		{"Deploy/*.yml", "deploy/web.yml", false},
	}
	for _, c := range cases {
		if got := fnmatch(c.glob, c.path); got != c.match {
			t.Errorf("fnmatch(%q, %q) = %v, want %v", c.glob, c.path, got, c.match)
		}
	}
}

func TestConfigPaths(t *testing.T) {
	got := ConfigPaths([]string{"deploy/*.yml"}, []string{
		"deploy/web.yml", "deploy/web.staging.yml", "deploy/web.production.yml", "deploy/web.eu.yml",
		"deploy/blog.yml", "README.md", "other/x.yml",
	})
	want := map[string][]string{"deploy/blog.yml": {""}, "deploy/web.yml": {"eu", "production", "staging"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ConfigPaths = %v, want %v", got, want)
	}

	// A destination file ends in .yml, as Kamal looks for, whatever the base
	// ends in.
	got = ConfigPaths([]string{"deploy/*"}, []string{
		"deploy/web.yml", "deploy/web.staging.yaml", "deploy/api.yaml", "deploy/api.eu.yml",
	})
	want = map[string][]string{"deploy/api.yaml": {"eu"}, "deploy/web.staging.yaml": {""}, "deploy/web.yml": {""}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ConfigPaths = %v, want %v", got, want)
	}
}

// A destination comes from a file name, so it is never empty, ".", "..", or
// holds a separator or NUL: such a file is a config of its own.
func TestConfigPathsNeverMakeABadDestination(t *testing.T) {
	got := ConfigPaths([]string{"deploy/*", "deploy/.*"}, []string{
		"deploy/web.yml", "deploy/web..yml", "deploy/...yml", "deploy/..yml",
		`deploy/web.a\b.yml`, "deploy/web.a\x00b.yml", "deploy/.yml", "deploy/.staging.yml",
	})
	want := map[string][]string{
		"deploy/...yml":         {""},
		"deploy/..yml":          {""},
		"deploy/.yml":           {"staging"},
		"deploy/web..yml":       {""},
		`deploy/web.a\b.yml`:    {""},
		"deploy/web.a\x00b.yml": {""},
		"deploy/web.yml":        {""},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ConfigPaths = %q, want %q", got, want)
	}
	for base, destinations := range got {
		for _, d := range destinations {
			if d != "" && !validDestination(d) {
				t.Errorf("%s has destination %q", base, d)
			}
		}
	}
}

func TestDestinationAndVersionPaths(t *testing.T) {
	cases := []struct{ got, want string }{
		{DestinationPath("deploy/web.yml", "staging"), "deploy/web.staging.yml"},
		{VersionPath("deploy/web.yml", "production"), "deploy/web.production.version"},
		{VersionPath("deploy/web.yml", ""), "deploy/web.version"},
		{DestinationPath("deploy/api.yaml", "eu"), "deploy/api.eu.yml"},
		{VersionPath("deploy/api.yaml", "eu"), "deploy/api.eu.version"},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("got %q, want %q", c.got, c.want)
		}
	}
	if got := AppName("web", "production"); got != "web · production" {
		t.Errorf("AppName = %q", got)
	}
	if got := AppName("web", ""); got != "web" {
		t.Errorf("AppName = %q", got)
	}
}
