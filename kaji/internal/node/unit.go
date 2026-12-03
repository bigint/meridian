package node

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"time"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/nodeapi"
)

// unitHost is the one host of every config built from a unit: kaji node
// deploys on its own server.
const unitHost = "local"

// unitRole is the role every unit's containers run as.
const unitRole = "web"

// appPrefix starts every app name kaji node deploys: anything else on the
// server, such as Meridian's own containers and Torii route, isn't its own.
const appPrefix = "svc-"

// healthTimeout is how long Torii waits for a new container to answer its
// health check.
const healthTimeout = 30 * time.Second

// defaultHealthPath is checked when a unit with domains names none: any
// answer below 400 at the root counts as healthy.
const defaultHealthPath = "/"

// appName is the Kaji app, and so the Torii service prefix, of a service.
func appName(service int64) string { return appPrefix + strconv.FormatInt(service, 10) }

// configFor turns a unit into the in-memory config deploy.RunHost takes, and
// the version to deploy: the image's tag.
func configFor(u nodeapi.Unit) (*appconfig.Config, string) {
	repo, version := splitImage(u.Image)
	role := appconfig.Role{
		Name:    unitRole,
		Hosts:   []string{unitHost},
		Port:    u.Port,
		Cmd:     u.Command,
		Env:     appconfig.Env{Clear: maps.Clone(u.Env)},
		Restart: dockerRestart(u.Restart),
	}
	if len(u.Domains) > 0 {
		path := u.HealthPath
		if path == "" {
			path = defaultHealthPath
		}
		role.HTTP = &appconfig.HTTP{
			Hosts:         u.Domains,
			TLS:           true,
			HealthPath:    path,
			HealthTimeout: healthTimeout,
		}
	}
	return &appconfig.Config{
		App:   appName(u.Service),
		Image: repo,
		Roles: []appconfig.Role{role},
	}, version
}

// splitImage splits "repo:tag" into repo and tag. A digest after the tag is
// dropped: the tag (d<deployment>) already names one build. No tag is
// "latest".
func splitImage(ref string) (repo, tag string) {
	if i := strings.Index(ref, "@"); i >= 0 {
		ref = ref[:i]
	}
	slash := strings.LastIndex(ref, "/")
	if i := strings.LastIndex(ref, ":"); i > slash {
		return ref[:i], ref[i+1:]
	}
	return ref, "latest"
}

// dockerRestart is the unit's restart policy as docker run --restart takes it.
func dockerRestart(r nodeapi.Restart) string {
	if r.Policy == "on-failure" && r.MaxRetries > 0 {
		return fmt.Sprintf("on-failure:%d", r.MaxRetries)
	}
	return r.Policy
}
