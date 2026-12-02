package appconfig

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

const overlayBase = "app: shop\nimage: ghcr.io/acme/shop\nservers:\n  web:\n    hosts: [a]\nenv:\n  clear:\n    A: \"1\"\n    B: \"2\"\n"

func TestOverlayMerges(t *testing.T) {
	files := map[string]string{
		"config/shop.yml":            overlayBase,
		"config/shop.production.yml": "servers:\n  web:\n    hosts: [b, c]\nenv:\n  clear:\n    B: \"3\"\n",
	}
	cfg, err := Load(files, "config/shop.yml", "production")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg.Roles[0].Hosts, []string{"b", "c"}) {
		t.Errorf("hosts = %v", cfg.Roles[0].Hosts)
	}
	if !reflect.DeepEqual(cfg.Env.Clear, map[string]string{"A": "1", "B": "3"}) {
		t.Errorf("env = %v", cfg.Env.Clear)
	}
	if cfg.Destination != "production" {
		t.Errorf("destination = %q", cfg.Destination)
	}
}

func TestOverlayAddsRoleAfterBase(t *testing.T) {
	files := map[string]string{
		"c/shop.yaml":         overlayBase,
		"c/shop.staging.yaml": "servers:\n  jobs:\n    hosts: [j]\n",
	}
	cfg, err := Load(files, "c/shop.yaml", "staging")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Roles) != 2 || cfg.Roles[0].Name != "web" || cfg.Roles[1].Name != "jobs" {
		t.Errorf("roles = %+v", cfg.Roles)
	}
}

func TestOverlayMissingIsError(t *testing.T) {
	_, err := Load(map[string]string{"config/shop.yml": overlayBase}, "config/shop.yml", "staging")
	e := asError(t, err)
	if e.File != "config/shop.staging.yml" || e.Line != 0 {
		t.Errorf("err = %+v", e)
	}
}

func TestOverlayErrorNamesOverlay(t *testing.T) {
	files := map[string]string{
		"config/shop.yml":            overlayBase,
		"config/shop.production.yml": "servers:\n  web:\n    hosts: [b]\n    prot: 1\n",
	}
	_, err := Load(files, "config/shop.yml", "production")
	e := asError(t, err)
	if e.File != "config/shop.production.yml" || e.Line != 4 || !strings.Contains(e.Message, `unknown key "prot"`) {
		t.Errorf("err = %+v", e)
	}
}

func TestOverlayValidationNamesOverlayLine(t *testing.T) {
	files := map[string]string{
		"config/shop.yml":            overlayBase,
		"config/shop.production.yml": "image: ghcr.io/acme/shop:1\n",
	}
	_, err := Load(files, "config/shop.yml", "production")
	e := asError(t, err)
	if e.File != "config/shop.production.yml" || e.Line != 1 {
		t.Errorf("err = %+v", e)
	}
}

func TestBadDestination(t *testing.T) {
	_, err := Load(map[string]string{"c.yml": overlayBase}, "c.yml", "Prod")
	asError(t, err)
}

func TestAliasAndMergeKeyRejected(t *testing.T) {
	tests := []struct {
		name, src, want string
		line            int
	}{
		{"merge", "app: a\nimage: i\nenv:\n  clear:\n    <<: {A: b}\n", "merge", 5},
		{"alias", "app: a\nimage: i\nvolumes: &v [a]\nlabels: *v\n", "alias", 4},
	}
	for _, tt := range tests {
		_, err := Load(map[string]string{"c.yml": tt.src}, "c.yml", "")
		e := asError(t, err)
		if e.Line != tt.line || !strings.Contains(e.Message, tt.want) {
			t.Errorf("%s: err = %+v", tt.name, e)
		}
	}
}

func TestHealthTimeoutOverride(t *testing.T) {
	src := "app: a\nimage: i\nservers:\n  web:\n    hosts: [h]\n    port: 1\n    http:\n      hosts: [x]\n      health_timeout: 45s\n"
	cfg, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Roles[0].HTTP.HealthTimeout; got != 45*time.Second {
		t.Errorf("timeout = %v", got)
	}
}

func TestHealthTimeoutBareInteger(t *testing.T) {
	src := "app: a\nimage: i\nservers:\n  web:\n    hosts: [h]\n    port: 1\n    http:\n      hosts: [x]\n      health_timeout: 30\n"
	_, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
	e := asError(t, err)
	if e.Line != 9 || !strings.Contains(e.Message, "30s") {
		t.Errorf("err = %+v", e)
	}
}

func TestHTTPNullIsPresent(t *testing.T) {
	// A bare http: is an http section (not an absent one), so it is held to
	// the http rules: it needs hosts.
	src := "app: a\nimage: i\nservers:\n  web:\n    hosts: [h]\n    port: 1\n    http:\n"
	_, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
	e := asError(t, err)
	if e.Line != 7 || !strings.Contains(e.Message, "http.hosts") {
		t.Errorf("err = %+v", e)
	}
}

func TestHTTPDefaults(t *testing.T) {
	src := "app: a\nimage: i\nservers:\n  web:\n    hosts: [h]\n    port: 1\n    http:\n      hosts: [x]\n"
	cfg, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
	if err != nil {
		t.Fatal(err)
	}
	h := cfg.Roles[0].HTTP
	if h == nil || h.HealthPath != "/up" || h.HealthTimeout != 30*time.Second {
		t.Errorf("http = %+v", h)
	}
}

func TestUnderscoreDestination(t *testing.T) {
	files := map[string]string{
		"config/shop.yml":         overlayBase,
		"config/shop.eu_west.yml": "env:\n  clear:\n    B: \"3\"\n",
	}
	cfg, err := Load(files, "config/shop.yml", "eu_west")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Destination != "eu_west" || cfg.Env.Clear["B"] != "3" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestValidDestination(t *testing.T) {
	for _, d := range []string{"production", "eu_west", "eu-west-1", "1st", "a", strings.Repeat("a", 40)} {
		if !ValidDestination(d) {
			t.Errorf("%q rejected", d)
		}
	}
	for _, d := range []string{"", "Prod", "_eu", "-eu", "eu.west", "eu west", strings.Repeat("a", 41)} {
		if ValidDestination(d) {
			t.Errorf("%q accepted", d)
		}
	}
}
