package templates

import (
	"strings"
	"testing"

	"github.com/bigint/meridian/kaji/appconfig"
)

func appVars(http string) map[string]string {
	return map[string]string{
		"app": "shop", "description": "Shop, a Rails app", "kind": "rails",
		"source_repo": "acme/shop", "image": "ghcr.io/acme/shop",
		"registry": "ghcr.io", "registry_username": "acme", "port": "3000",
		"hosts": "[web-1.example.com]", "http": http, "env": "",
	}
}

const railsEnv = "env:\n  secret: [SECRET_KEY_BASE]\n"

const httpBlock = "    http:\n" +
	"      hosts: [shop.example.com]\n" +
	"      log_request_headers: [Cf-Connecting-Ip, Cf-Ipcountry, Cf-Ray]\n"

func load(t *testing.T, name, text string) *appconfig.Config {
	t.Helper()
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
