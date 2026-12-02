package appconfigs_test

import (
	"context"
	"os"
	"slices"
	"testing"

	"github.com/bigint/meridian/server/internal/appconfigs"
	"github.com/bigint/meridian/server/internal/appconfigs/appconfigstest"
	"github.com/bigint/meridian/server/internal/store"
)

func shop(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../../kaji/appconfig/testdata/shop.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func ptr[T any](v T) *T { return &v }

func TestParseMapsConfig(t *testing.T) {
	files := map[string]string{"config/shop.yml": shop(t)}
	results, err := appconfigs.Parser{}.Parse(context.Background(), files, []appconfigs.Entry{{Path: "config/shop.yml"}})
	if err != nil || len(results) != 1 {
		t.Fatalf("Parse = %v, %v", results, err)
	}
	r := results[0]
	if r.Error != nil {
		t.Fatalf("Error = %+v", r.Error)
	}
	if r.Path != "config/shop.yml" || r.Service != "shop" || r.Image != "ghcr.io/acme/shop" {
		t.Errorf("path/service/image = %q, %q, %q", r.Path, r.Service, r.Image)
	}
	wantRoles := store.Roles{
		{Name: "web", Hosts: []string{"web-1.example.com"}, Proxy: true},
		{Name: "jobs", Hosts: []string{"web-1.example.com"}, Proxy: false},
	}
	if len(r.Roles) != 2 || r.Roles[0].Name != "web" || !r.Roles[0].Proxy || r.Roles[1].Name != "jobs" || r.Roles[1].Proxy ||
		!slices.Equal(r.Roles[0].Hosts, wantRoles[0].Hosts) || !slices.Equal(r.Roles[1].Hosts, wantRoles[1].Hosts) {
		t.Errorf("Roles = %+v, want %+v", r.Roles, wantRoles)
	}
	if len(r.Accessories) != 1 {
		t.Fatalf("Accessories = %+v", r.Accessories)
	}
	a := r.Accessories[0]
	if a.Name != "db" || a.Service != "shop-db" || a.Image != "postgres:17" ||
		!slices.Equal(a.Hosts, []string{"db-1.example.com"}) || !slices.Equal(a.Secrets, []string{"POSTGRES_PASSWORD"}) {
		t.Errorf("Accessory = %+v", a)
	}
	if !slices.Equal(r.Hostnames, []string{"shop.example.com"}) {
		t.Errorf("Hostnames = %v", r.Hostnames)
	}
	if !slices.Equal(r.Secrets, []string{"POSTGRES_PASSWORD", "REGISTRY_PASSWORD", "SECRET_KEY_BASE"}) {
		t.Errorf("Secrets = %v", r.Secrets)
	}
	if r.Labels["meridian.kind"] != "rails" {
		t.Errorf("Labels = %v", r.Labels)
	}
}

func TestParseDestination(t *testing.T) {
	files := map[string]string{
		"config/shop.yml":            shop(t),
		"config/shop.production.yml": "image: ghcr.io/acme/shop-prod\n",
	}
	results, err := appconfigs.Parser{}.Parse(context.Background(), files, []appconfigs.Entry{
		{Path: "config/shop.yml"},
		{Path: "config/shop.yml", Destination: ptr("production")},
	})
	if err != nil || len(results) != 2 {
		t.Fatalf("Parse = %v, %v", results, err)
	}
	if results[0].Image != "ghcr.io/acme/shop" {
		t.Errorf("base Image = %q", results[0].Image)
	}
	r := results[1]
	if r.Error != nil || r.Image != "ghcr.io/acme/shop-prod" || r.Destination == nil || *r.Destination != "production" {
		t.Errorf("destination result = %+v (error %+v)", r, r.Error)
	}
}

func TestParseErrorPerConfig(t *testing.T) {
	files := map[string]string{
		"config/shop.yml": "service: shop\n",
		"config/good.yml": appconfigstest.Good("good"),
	}
	results, err := appconfigs.Parser{}.Parse(context.Background(), files, []appconfigs.Entry{
		{Path: "config/shop.yml"}, {Path: "config/good.yml"},
	})
	if err != nil || len(results) != 2 {
		t.Fatalf("Parse = %v, %v", results, err)
	}
	e := results[0].Error
	if e == nil || e.Class != "appconfig.Error" || appconfigs.ErrorClass != "appconfig.Error" ||
		e.File == nil || *e.File != "config/shop.yml" || e.Line == nil || *e.Line != 1 || e.Message == "" {
		t.Errorf("Error = %+v", e)
	}
	if results[1].Error != nil || results[1].Service != "good" {
		t.Errorf("second result = %+v", results[1])
	}
}

func TestParseErrorWithoutLine(t *testing.T) {
	results, err := appconfigs.Parser{}.Parse(context.Background(), map[string]string{},
		[]appconfigs.Entry{{Path: "config/missing.yml"}})
	if err != nil || len(results) != 1 {
		t.Fatalf("Parse = %v, %v", results, err)
	}
	e := results[0].Error
	if e == nil || e.Line != nil || e.File == nil {
		t.Errorf("Error = %+v, want a file and no line", e)
	}
}

func TestParseCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := appconfigs.Parser{}.Parse(ctx, map[string]string{"config/good.yml": appconfigstest.Good("good")},
		[]appconfigs.Entry{{Path: "config/good.yml"}})
	if err != context.Canceled {
		t.Errorf("err = %v, want context.Canceled", err)
	}
}

func TestParseAccessorySecretAlias(t *testing.T) {
	src := "app: edge\naccessories:\n  tunnel:\n    image: cloudflare/cloudflared:1\n    hosts: [h]\n    env: {secret: [\"TUNNEL_TOKEN:TUNNEL_TOKEN_EDGE\"]}\n"
	results, err := appconfigs.Parser{}.Parse(context.Background(), map[string]string{"config/edge.yml": src}, []appconfigs.Entry{{Path: "config/edge.yml"}})
	if err != nil || len(results) != 1 || results[0].Error != nil {
		t.Fatalf("Parse = %+v, %v", results, err)
	}
	if got := results[0].Accessories[0].Secrets; !slices.Equal(got, []string{"TUNNEL_TOKEN_EDGE"}) {
		t.Errorf("accessory Secrets = %v", got)
	}
}
