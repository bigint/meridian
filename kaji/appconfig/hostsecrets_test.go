package appconfig

import (
	"reflect"
	"testing"
)

func hostSecretsCfg() *Config {
	return &Config{
		App: "shop", Image: "ghcr.io/acme/shop",
		Env: Env{Secret: []string{"APP_S"}},
		Roles: []Role{
			{Name: "web", Hosts: []string{"h1"}, Env: Env{Secret: []string{"WEB_S", "ALIAS:WEB_SRC"}}},
			{Name: "jobs", Hosts: []string{"h2"}, Env: Env{Secret: []string{"JOBS_S"}}},
		},
		Registry: Registry{Server: "ghcr.io", Username: "acme", Password: "REG"},
	}
}

func TestRoleSecrets(t *testing.T) {
	cfg := hostSecretsCfg()
	if got, want := cfg.RoleSecrets("h1"), []string{"APP_S", "REG", "WEB_S", "WEB_SRC"}; !reflect.DeepEqual(got, want) {
		t.Errorf("RoleSecrets(h1) = %v, want %v", got, want)
	}
	if got := cfg.RoleSecrets("h3"); got == nil || len(got) != 0 {
		t.Errorf("RoleSecrets(h3) = %#v, want empty: no role there", got)
	}
	cfg.Registry.Server = ""
	if got, want := cfg.RoleSecrets("h2"), []string{"APP_S", "JOBS_S"}; !reflect.DeepEqual(got, want) {
		t.Errorf("RoleSecrets(h2) without registry server = %v, want %v", got, want)
	}
}

func TestSecretRef(t *testing.T) {
	for entry, want := range map[string][2]string{
		"TUNNEL_TOKEN:TUNNEL_TOKEN_EDGE": {"TUNNEL_TOKEN", "TUNNEL_TOKEN_EDGE"},
		"PLAIN":                          {"PLAIN", "PLAIN"},
	} {
		if env, source := SecretRef(entry); env != want[0] || source != want[1] {
			t.Errorf("SecretRef(%q) = %q, %q", entry, env, source)
		}
	}
}

func TestRoleRunsOn(t *testing.T) {
	r := Role{Hosts: []string{"h1"}}
	if !r.RunsOn("h1") || r.RunsOn("h2") {
		t.Errorf("RunsOn(h1)=%v RunsOn(h2)=%v", r.RunsOn("h1"), r.RunsOn("h2"))
	}
}

func TestHosts(t *testing.T) {
	cfg := &Config{Roles: []Role{{Hosts: []string{"h2", "h1"}}, {Hosts: []string{"h1", "h3"}}}}
	if got, want := cfg.Hosts(), []string{"h2", "h1", "h3"}; !reflect.DeepEqual(got, want) {
		t.Errorf("Hosts = %v, want %v", got, want)
	}
}
