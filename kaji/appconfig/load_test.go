package appconfig

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func TestLoadBase(t *testing.T) {
	data, err := os.ReadFile("testdata/shop.yml")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(map[string]string{"config/shop.yml": string(data)}, "config/shop.yml", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.App != "shop" || cfg.Image != "ghcr.io/acme/shop" {
		t.Errorf("app/image = %q %q", cfg.App, cfg.Image)
	}
	if len(cfg.Roles) != 2 || cfg.Roles[0].Name != "web" || cfg.Roles[1].Name != "jobs" {
		t.Fatalf("roles = %+v", cfg.Roles)
	}
	web := cfg.Roles[0]
	if web.Port != 3000 || web.HTTP == nil || web.HTTP.HealthPath != "/up" || web.HTTP.HealthTimeout != 30*time.Second || !web.HTTP.TLS {
		t.Errorf("web = %+v http=%+v", web, web.HTTP)
	}
	if web.Env.Clear["WEB_CONCURRENCY"] != "2" {
		t.Errorf("web env = %+v", web.Env)
	}
	if cfg.Roles[1].HTTP != nil {
		t.Errorf("jobs HTTP = %+v, want nil", cfg.Roles[1].HTTP)
	}
	if cfg.SSH != (SSH{User: "root", Port: 22, KnownHosts: "config/known_hosts"}) {
		t.Errorf("ssh = %+v", cfg.SSH)
	}
	if cfg.Registry.Password != "REGISTRY_PASSWORD" || cfg.Env.Secret[0] != "SECRET_KEY_BASE" {
		t.Errorf("registry/env = %+v %+v", cfg.Registry, cfg.Env)
	}
	if len(cfg.Accessories) != 1 || cfg.Accessories[0].Name != "db" || cfg.Accessories[0].Image != "postgres:17" {
		t.Errorf("accessories = %+v", cfg.Accessories)
	}
}

func TestLoadDefaults(t *testing.T) {
	src := "app: a\nimage: i\nservers:\n  web:\n    hosts: [h]\n    port: 1\n    http:\n      hosts: [a.example.com]\n"
	cfg, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
	if err != nil {
		t.Fatal(err)
	}
	h := cfg.Roles[0].HTTP
	if h.HealthPath != "/up" || h.HealthTimeout != 30*time.Second || cfg.SSH.User != "root" || cfg.SSH.Port != 22 {
		t.Errorf("defaults = %+v %+v", h, cfg.SSH)
	}
}

func asError(t *testing.T, err error) *Error {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) {
		t.Fatalf("err = %v, want *Error", err)
	}
	return e
}

func TestLoadUnknownKey(t *testing.T) {
	src := "app: shop\nimage: x\nimagez: x\n"
	_, err := Load(map[string]string{"config/shop.yml": src}, "config/shop.yml", "")
	e := asError(t, err)
	if e.File != "config/shop.yml" || e.Line != 3 || !strings.Contains(e.Message, `unknown key "imagez"`) {
		t.Errorf("err = %+v", e)
	}
}

func TestLoadUnknownNestedKey(t *testing.T) {
	src := "app: a\nimage: i\nservers:\n  web:\n    http:\n      hosts: [a]\n      tlss: true\n"
	_, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
	e := asError(t, err)
	if e.Line != 7 || !strings.Contains(e.Message, `unknown key "tlss"`) {
		t.Errorf("err = %+v", e)
	}
}

func TestLoadBadYAML(t *testing.T) {
	src := "app: shop\nimage: x\n  bad: y\n"
	_, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
	e := asError(t, err)
	if e.File != "c.yml" || e.Line != 3 {
		t.Errorf("err = %+v", e)
	}
}

func TestLoadWrongType(t *testing.T) {
	src := "app: a\nimage: i\nservers:\n  web:\n    port: lots\n"
	_, err := Load(map[string]string{"c.yml": src}, "c.yml", "")
	e := asError(t, err)
	if e.Line != 5 {
		t.Errorf("err = %+v", e)
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(map[string]string{}, "c.yml", "")
	if e := asError(t, err); e.File != "c.yml" || e.Line != 0 {
		t.Errorf("err = %+v", e)
	}
}

func TestErrorString(t *testing.T) {
	if got := (&Error{File: "a.yml", Line: 3, Message: "m"}).Error(); got != "a.yml:3: m" {
		t.Errorf("got %q", got)
	}
	if got := (&Error{File: "a.yml", Message: "m"}).Error(); got != "a.yml: m" {
		t.Errorf("got %q", got)
	}
}
