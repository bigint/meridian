package appconfig

import (
	"reflect"
	"slices"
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
		Accessories: []Accessory{
			{Name: "db", Image: "postgres:17", Hosts: []string{"h3"}, Env: Env{Secret: []string{"DB_S"}}},
			{Name: "cache", Image: "ghcr.io/acme/cache:1", Hosts: []string{"h4"}, Env: Env{Secret: []string{"CACHE_S"}}},
		},
	}
}

func TestRoleSecrets(t *testing.T) {
	cfg := hostSecretsCfg()
	if got, want := cfg.RoleSecrets("h1"), []string{"APP_S", "REG", "WEB_S", "WEB_SRC"}; !reflect.DeepEqual(got, want) {
		t.Errorf("RoleSecrets(h1) = %v, want %v", got, want)
	}
	if got := cfg.RoleSecrets("h3"); len(got) != 0 {
		t.Errorf("RoleSecrets(h3) = %v, want none: no role there", got)
	}
	cfg.Registry.Server = ""
	if got, want := cfg.RoleSecrets("h2"), []string{"APP_S", "JOBS_S"}; !reflect.DeepEqual(got, want) {
		t.Errorf("RoleSecrets(h2) without registry server = %v, want %v", got, want)
	}
}

func TestHostSecrets(t *testing.T) {
	cfg := hostSecretsCfg()
	cases := map[string][]string{
		"h1": {"APP_S", "REG", "WEB_S", "WEB_SRC"},
		"h2": {"APP_S", "JOBS_S", "REG"},
		"h3": {"DB_S"},           // postgres comes from docker.io: no login
		"h4": {"CACHE_S", "REG"}, // from the app's registry
		"h9": {},
	}
	for host, want := range cases {
		if got := cfg.HostSecrets(host); !reflect.DeepEqual(got, want) {
			t.Errorf("HostSecrets(%s) = %v, want %v", host, got, want)
		}
	}
}

func TestAccessoryUsesRegistry(t *testing.T) {
	cfg := hostSecretsCfg()
	cases := map[string]bool{
		"ghcr.io/acme/cache:1":     true,
		"postgres:17":              false,
		"library/redis:7":          false,
		"quay.io/x/y:1":            false,
		"localhost/x:1":            false,
		"ghcr.io:443/acme/cache:1": false,
	}
	for image, want := range cases {
		if got := cfg.AccessoryUsesRegistry(Accessory{Image: image}); got != want {
			t.Errorf("AccessoryUsesRegistry(%s) = %v, want %v", image, got, want)
		}
	}
	cfg.Registry.Server = ""
	if cfg.AccessoryUsesRegistry(Accessory{Image: "ghcr.io/acme/cache:1"}) {
		t.Error("no registry server, yet the accessory logs in")
	}
}

func TestHostSecretsStarRole(t *testing.T) {
	cfg := hostSecretsCfg()
	cfg.Roles = append(cfg.Roles, Role{Name: "all", Hosts: []string{AllNodes}, Env: Env{Secret: []string{"ALL_S"}}})
	for _, host := range []string{"h1", "h2", "h9"} {
		got := cfg.RoleSecrets(host)
		if !slices.Contains(got, "ALL_S") {
			t.Errorf("RoleSecrets(%s) = %v, want ALL_S", host, got)
		}
	}
	if got := cfg.HostSecrets("h9"); !slices.Contains(got, "ALL_S") || !slices.Contains(got, "REG") {
		t.Errorf("HostSecrets(h9) = %v", got)
	}
}
