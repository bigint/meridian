package deploy

import (
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/internal/docker"
)

var epoch = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

func ctr(app, role, dest, version, state, imageID string, age int) docker.Container {
	return docker.Container{
		ID:      "id-" + version,
		Name:    ContainerName(app, role, dest, version),
		ImageID: imageID,
		State:   state,
		Labels:  Labels(app, role, dest, version),
		Created: epoch.Add(time.Duration(age) * time.Minute),
	}
}

func names(cs []docker.Container) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name)
	}
	return out
}

func cfg() *appconfig.Config {
	return &appconfig.Config{
		App:         "shop",
		Destination: "production",
		Roles: []appconfig.Role{
			{Name: "web", Hosts: []string{"h1", "h2"}},
			{Name: "worker", Hosts: []string{"h2"}},
		},
	}
}

func TestNames(t *testing.T) {
	if got := ContainerName("shop", "web", "production", "v42"); got != "shop-web-production-v42" {
		t.Fatal(got)
	}
	if got := ContainerName("shop", "web", "", "v42"); got != "shop-web-v42" {
		t.Fatal(got)
	}
	if got := Service("shop", "web", "production"); got != "shop-web-production" {
		t.Fatal(got)
	}
	if got := Service("shop", "web", ""); got != "shop-web" {
		t.Fatal(got)
	}
	if got := LockName("shop", ""); got != "kaji-lock-shop" {
		t.Fatal(got)
	}
	if got := LockName("shop", "production"); got != "kaji-lock-shop-production" {
		t.Fatal(got)
	}
	want := map[string]string{"service": "shop", "role": "web", "destination": "", "meridian.version": "v1"}
	got := Labels("shop", "web", "", "v1")
	if !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	got["x"] = "y"
	if _, ok := Labels("shop", "web", "", "v1")["x"]; ok {
		t.Fatal("Labels shares its map")
	}
}

func TestPlanSameVersionKeeps(t *testing.T) {
	c := cfg()
	ex := []docker.Container{ctr("shop", "web", "production", "v42", "running", "sha:a", 10)}
	p := Plan(c, "h1", "v42", "sha:a", nil, ex)
	if len(p) != 1 {
		t.Fatalf("%d plans", len(p))
	}
	if !p[0].Keep || p[0].Rename != nil || len(p[0].Stop) != 0 || len(p[0].Prune) != 0 {
		t.Fatalf("%+v", p[0])
	}
}

func TestPlanSameNameOtherImage(t *testing.T) {
	c := cfg()
	ex := []docker.Container{ctr("shop", "web", "production", "v42", "running", "sha:old", 10)}
	p := Plan(c, "h1", "v42", "sha:new", nil, ex)[0]
	if p.Keep || p.Rename == nil || p.Rename.Name != "shop-web-production-v42" {
		t.Fatalf("%+v", p)
	}
	if !slices.Equal(names(p.Stop), []string{"shop-web-production-v42"}) {
		t.Fatalf("running renamed container must be stopped: %v", names(p.Stop))
	}
}

func TestPlanSameNameStopped(t *testing.T) {
	c := cfg()
	ex := []docker.Container{ctr("shop", "web", "production", "v42", "exited", "sha:a", 10)}
	p := Plan(c, "h1", "v42", "sha:a", nil, ex)[0]
	if p.Keep || p.Rename == nil || len(p.Stop) != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestPlanStopsAndPrunes(t *testing.T) {
	c := cfg()
	var ex []docker.Container
	for i := 30; i <= 39; i++ {
		ex = append(ex, ctr("shop", "web", "production", fmt.Sprintf("v%d", i), "exited", "sha:x", i))
	}
	ex = append(ex,
		ctr("shop", "web", "production", "v41", "running", "sha:x", 41),
		ctr("shop", "web", "production", "v40", "running", "sha:x", 40),
	)
	p := Plan(c, "h1", "v42", "sha:n", nil, ex)[0]
	if p.Keep || p.Rename != nil {
		t.Fatalf("%+v", p)
	}
	if !slices.Equal(names(p.Stop), []string{"shop-web-production-v40", "shop-web-production-v41"}) {
		t.Fatalf("stop %v", names(p.Stop))
	}
	var want []string
	for i := 30; i <= 36; i++ {
		want = append(want, fmt.Sprintf("shop-web-production-v%d", i))
	}
	if !slices.Equal(names(p.Prune), want) {
		t.Fatalf("prune %v want %v", names(p.Prune), want)
	}
}

func TestPlanKeepNotCountedOrPruned(t *testing.T) {
	c := cfg()
	ex := []docker.Container{ctr("shop", "web", "production", "v9", "running", "sha:a", 99)}
	for i := 0; i < 7; i++ {
		ex = append(ex, ctr("shop", "web", "production", fmt.Sprintf("o%d", i), "exited", "sha:x", i))
	}
	p := Plan(c, "h1", "v9", "sha:a", nil, ex)[0]
	if !p.Keep || len(p.Stop) != 0 {
		t.Fatalf("%+v", p)
	}
	if !slices.Equal(names(p.Prune), []string{"shop-web-production-o0", "shop-web-production-o1"}) {
		t.Fatalf("prune %v", names(p.Prune))
	}
}

func TestPlanIgnoresOtherLabels(t *testing.T) {
	c := cfg()
	ex := []docker.Container{
		ctr("shop", "web", "staging", "v1", "running", "sha:x", 1),
		ctr("shop", "worker", "production", "v1", "running", "sha:x", 2),
		ctr("other", "web", "production", "v1", "running", "sha:x", 3),
		ctr("shop", "web", "production", "v0", "running", "sha:x", 4),
	}
	p := Plan(c, "h1", "v2", "sha:n", nil, ex)[0]
	if !slices.Equal(names(p.Stop), []string{"shop-web-production-v0"}) {
		t.Fatalf("stop %v", names(p.Stop))
	}
	// A mislabelled container with the target name is not ours either.
	ex = []docker.Container{ctr("shop", "web", "staging", "v2", "running", "sha:n", 1)}
	ex[0].Name = "shop-web-production-v2"
	p = Plan(c, "h1", "v2", "sha:n", nil, ex)[0]
	if p.Keep || p.Rename != nil || len(p.Stop) != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestPlanOnlyRolesOnHost(t *testing.T) {
	c := cfg()
	if p := Plan(c, "h1", "v1", "sha:a", nil, nil); len(p) != 1 || p[0].Role.Name != "web" || p[0].Name != "shop-web-production-v1" {
		t.Fatalf("%+v", p)
	}
	p := Plan(c, "h2", "v1", "sha:a", nil, nil)
	if len(p) != 2 || p[0].Role.Name != "web" || p[1].Role.Name != "worker" {
		t.Fatalf("%+v", p)
	}
	if p := Plan(c, "nope", "v1", "sha:a", nil, nil); len(p) != 0 {
		t.Fatalf("%+v", p)
	}
}

func TestPlanSpecHashChangedReplaces(t *testing.T) {
	c := ctr("shop", "web", "production", "v1", "running", "img1", 1)
	c.Labels[SpecHashLabel] = "old"
	p := Plan(cfg(), "h1", "v1", "img1", map[string]string{"web": "new"}, []docker.Container{c})
	if p[0].Keep || p[0].Rename == nil || p[0].Rename.ID != c.ID {
		t.Fatalf("%+v", p[0])
	}
}

func TestPlanSpecHashSameKeeps(t *testing.T) {
	c := ctr("shop", "web", "production", "v1", "running", "img1", 1)
	c.Labels[SpecHashLabel] = "same"
	p := Plan(cfg(), "h1", "v1", "img1", map[string]string{"web": "same"}, []docker.Container{c})
	if !p[0].Keep || p[0].Rename != nil {
		t.Fatalf("%+v", p[0])
	}
}

func TestPlanMissingSpecHashKeeps(t *testing.T) {
	c := ctr("shop", "web", "production", "v1", "running", "img1", 1)
	p := Plan(cfg(), "h1", "v1", "img1", map[string]string{"web": "new"}, []docker.Container{c})
	if !p[0].Keep || p[0].Rename != nil {
		t.Fatalf("%+v", p[0])
	}
}
