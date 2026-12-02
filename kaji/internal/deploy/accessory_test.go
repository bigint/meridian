package deploy

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/internal/docker"
)

func accCfg(hosts ...string) *appconfig.Config {
	cfg := runCfg("web1")
	cfg.Accessories = []appconfig.Accessory{{
		Name: "db", Image: "postgres:17", Hosts: hosts,
		Ports:   []string{"127.0.0.1:5432:5432"},
		Cmd:     []string{"postgres", "-c", "fsync=on"},
		Env:     appconfig.Env{Clear: map[string]string{"POSTGRES_USER": "shop"}, Secret: []string{"POSTGRES_PASSWORD"}},
		Volumes: []string{"shop_db:/var/lib/postgresql/data"},
	}}
	return cfg
}

func accCluster(hosts ...string) (*cluster, Options) {
	c := newCluster(hosts...)
	o := c.options(nil)
	o.Getenv = func(k string) string {
		if k == "POSTGRES_PASSWORD" {
			return "pg1"
		}
		return secrets[k]
	}
	return c, o
}

func TestAccessoryUpCreates(t *testing.T) {
	cfg := accCfg("db1")
	c, o := accCluster("db1")
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	f := c.fakes["db1"]
	ctr, ok := f.get("shop-db")
	if !ok || ctr.State != "running" {
		t.Fatalf("shop-db: %+v %v", ctr, ok)
	}
	s := f.specs["shop-db"]
	if s.Image != "postgres:17" || s.Network != "meridian" ||
		!slices.Equal(s.Ports, []string{"127.0.0.1:5432:5432"}) ||
		!slices.Equal(s.Volumes, []string{"shop_db:/var/lib/postgresql/data"}) ||
		!slices.Equal(s.Cmd, []string{"postgres", "-c", "fsync=on"}) ||
		!slices.Equal(s.Env, []string{"POSTGRES_PASSWORD=pg1", "POSTGRES_USER=shop"}) {
		t.Fatalf("spec: %+v", s)
	}
	if count(f.Calls(), "Create kaji-lock-shop") != 1 || count(f.Calls(), "Remove kaji-lock-shop") != 1 {
		t.Fatalf("lock not taken and released: %v", f.Calls())
	}
	if _, ok := f.get("kaji-lock-shop"); ok {
		t.Fatal("lock left behind")
	}
}

func TestAccessoryOwnNetwork(t *testing.T) {
	cfg := accCfg("db1")
	cfg.Accessories[0].Network = "meridian-agent"
	c, o := accCluster("db1")
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	f := c.fakes["db1"]
	if got := f.specs["shop-db"].Network; got != "meridian-agent" {
		t.Fatalf("network = %q", got)
	}
	if count(f.Calls(), "EnsureNetwork meridian-agent") != 1 {
		t.Fatalf("calls: %v", f.Calls())
	}
}

func TestAccessoryLabels(t *testing.T) {
	cfg := accCfg("db1")
	c, o := accCluster("db1")
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	ctr, _ := c.fakes["db1"].get("shop-db")
	if ctr.Labels["service"] != "shop-db" {
		t.Fatalf("labels: %v", ctr.Labels)
	}
	if _, ok := ctr.Labels["role"]; ok {
		t.Fatalf("accessory has a role label: %v", ctr.Labels)
	}
	if len(ctr.Labels[hashLabel]) != 64 || len(ctr.Labels) != 2 {
		t.Fatalf("labels: %v", ctr.Labels)
	}
}

func TestAccessoryUpIdempotent(t *testing.T) {
	cfg := accCfg("db1")
	c, o := accCluster("db1")
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	f := c.fakes["db1"]
	before := len(f.Calls())
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	for _, call := range f.Calls()[before:] {
		if strings.HasPrefix(call, "Create shop-db") || strings.HasPrefix(call, "Stop shop-db") || strings.HasPrefix(call, "Remove shop-db") {
			t.Fatalf("second up touched the accessory: %s", call)
		}
	}
}

func TestAccessoryUpReplacesOnChange(t *testing.T) {
	cfg := accCfg("db1")
	c, o := accCluster("db1")
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	f := c.fakes["db1"]
	old, _ := f.get("shop-db")
	before := len(f.Calls())
	cfg.Accessories[0].Env.Clear["POSTGRES_USER"] = "shopper"
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	cur, _ := f.get("shop-db")
	if cur.ID == old.ID || cur.State != "running" || cur.Labels[hashLabel] == old.Labels[hashLabel] {
		t.Fatalf("not replaced: old %+v new %+v", old, cur)
	}
	calls := f.Calls()[before:]
	inOrder(t, calls, "Stop shop-db", "Remove shop-db", "Create shop-db")
	if s := f.specs["shop-db"]; !slices.Equal(s.Volumes, []string{"shop_db:/var/lib/postgresql/data"}) ||
		!slices.Contains(s.Env, "POSTGRES_USER=shopper") {
		t.Fatalf("spec: %+v", s)
	}
}

func TestAccessoryUpReplacesOnRotatedSecret(t *testing.T) {
	cfg := accCfg("db1")
	c, o := accCluster("db1")
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	old, _ := c.fakes["db1"].get("shop-db")
	o.Getenv = func(k string) string {
		if k == "POSTGRES_PASSWORD" {
			return "pg2"
		}
		return secrets[k]
	}
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	cur, _ := c.fakes["db1"].get("shop-db")
	if cur.ID == old.ID {
		t.Fatal("rotated secret did not replace the container")
	}
}

func TestAccessoryUnknownName(t *testing.T) {
	cfg := accCfg("db1")
	cfg.Accessories = append(cfg.Accessories, appconfig.Accessory{Name: "cache", Image: "redis:7", Hosts: []string{"db1"}})
	c, o := accCluster("db1")
	for _, fn := range []func(context.Context, *appconfig.Config, string, Options) error{AccessoryUp, AccessoryDown} {
		err := fn(context.Background(), cfg, "nope", o)
		if err == nil || !strings.Contains(err.Error(), `"nope"`) || !strings.Contains(err.Error(), "db, cache") {
			t.Fatalf("err: %v", err)
		}
	}
	if len(c.connects) != 0 {
		t.Fatalf("connected: %v", c.connects)
	}
}

func TestAccessoryUpMissingSecrets(t *testing.T) {
	cfg := accCfg("db1")
	c, o := accCluster("db1")
	o.Getenv = func(string) string { return "" }
	err := AccessoryUp(context.Background(), cfg, "db", o)
	if err == nil || err.Error() != "missing secrets: POSTGRES_PASSWORD" {
		t.Fatalf("err: %v", err)
	}
	if len(c.connects) != 0 {
		t.Fatalf("connected: %v", c.connects)
	}
}

func TestAccessoryUpRegistryAuth(t *testing.T) {
	// Other secrets are unset: only the accessory's (and the registry
	// password, when auth applies) are required.
	only := func(names ...string) func(string) string {
		return func(k string) string {
			if slices.Contains(names, k) {
				return "x"
			}
			return ""
		}
	}

	cfg := accCfg("db1")
	cfg.Accessories[0].Image = "registry.example.com/db:1"
	c, o := accCluster("db1")
	o.Getenv = only("POSTGRES_PASSWORD")
	if err := AccessoryUp(context.Background(), cfg, "db", o); err == nil || !strings.Contains(err.Error(), "REGISTRY_PASSWORD") {
		t.Fatalf("err: %v", err)
	}
	o.Getenv = only("POSTGRES_PASSWORD", "REGISTRY_PASSWORD")
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	a := c.fakes["db1"].pulls["registry.example.com/db:1"]
	if a == nil || a.Server != "registry.example.com" || a.Username != "bot" || a.Password != "x" {
		t.Fatalf("auth: %+v", a)
	}

	cfg = accCfg("db1")
	c, o = accCluster("db1")
	o.Getenv = only("POSTGRES_PASSWORD")
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	if a := c.fakes["db1"].pulls["postgres:17"]; a != nil {
		t.Fatalf("auth for another registry: %+v", a)
	}
}

func TestAccessoryUpUnhealthyNamesHost(t *testing.T) {
	cfg := accCfg("db1", "db2")
	c, o := accCluster("db1", "db2")
	c.fakes["db2"].startState["shop-db"] = "exited"
	err := AccessoryUp(context.Background(), cfg, "db", o)
	if err == nil || !strings.HasPrefix(err.Error(), "db2: ") || strings.Contains(err.Error(), "db1:") {
		t.Fatalf("err: %v", err)
	}
	if ctr, _ := c.fakes["db1"].get("shop-db"); ctr.State != "running" {
		t.Fatal("db1 not up")
	}
}

func TestAccessoryUpOnlyAccessoryHosts(t *testing.T) {
	cfg := accCfg("db1")
	c, o := accCluster("db1", "web1")
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(c.connects, []string{"db1"}) {
		t.Fatalf("connects: %v", c.connects)
	}
}

func TestAccessoryDown(t *testing.T) {
	cfg := accCfg("db1")
	c, o := accCluster("db1")
	var out bytes.Buffer
	o.Out = &out
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	f := c.fakes["db1"]
	if err := AccessoryDown(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.get("shop-db"); ok {
		t.Fatal("still there")
	}
	inOrder(t, f.Calls(), "Stop shop-db", "Remove shop-db")
	for _, call := range f.Calls() {
		if strings.Contains(call, "olume") {
			t.Fatalf("touched volumes: %s", call)
		}
	}
	// Down again, with nothing there, is not an error.
	if err := AccessoryDown(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	// Down needs no secrets.
	o.Getenv = func(string) string { return "" }
	if err := AccessoryDown(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
}

func TestAccessoryDownRefusesLockedApp(t *testing.T) {
	cfg := accCfg("db1")
	c, o := accCluster("db1")
	f := c.fakes["db1"]
	f.add(docker.Container{Name: LockName("shop", ""), State: "created", Labels: map[string]string{LockHolderLabel: "ci-1"}})
	if err := AccessoryDown(context.Background(), cfg, "db", o); err == nil || !strings.Contains(err.Error(), "lock held by ci-1") {
		t.Fatalf("err: %v", err)
	}
}

func TestAccessorySecretAlias(t *testing.T) {
	cfg := accCfg("db1")
	cfg.Accessories[0].Env = appconfig.Env{Secret: []string{"TUNNEL_TOKEN:TUNNEL_TOKEN_EDGE"}}
	c := newCluster("db1")
	o := c.options(nil)
	o.Getenv = func(k string) string {
		if k == "TUNNEL_TOKEN_EDGE" {
			return "tok"
		}
		return secrets[k]
	}
	if err := AccessoryUp(context.Background(), cfg, "db", o); err != nil {
		t.Fatal(err)
	}
	if env := c.fakes["db1"].specs["shop-db"].Env; !slices.Equal(env, []string{"TUNNEL_TOKEN=tok"}) {
		t.Fatalf("env = %v", env)
	}
}
