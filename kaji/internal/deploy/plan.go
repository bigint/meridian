package deploy

import (
	"cmp"
	"slices"

	"github.com/bigint/meridian/kaji/appconfig"
	"github.com/bigint/meridian/kaji/internal/docker"
)

// keepStopped is how many old versions stay on a host, running or stopped.
const keepStopped = 5

// RolePlan is what to do for one role on one host.
type RolePlan struct {
	Role appconfig.Role
	// Name is the target container name.
	Name string
	// Keep: a running container with Name, the target image and the target spec
	// exists.
	Keep bool
	// Rename: a container already holds Name but is stopped or has another
	// image. The runner renames it out of the way before creating the new one.
	Rename *docker.Container
	// Stop: running containers of this role other than the kept or new one,
	// oldest first.
	Stop []docker.Container
	// Prune: stopped containers beyond the newest five, oldest first.
	Prune []docker.Container
}

// Plan returns one RolePlan per role on host, in config order. existing holds
// containers seen on the host; any whose service, role or destination label
// does not match the role is ignored. hashes maps a role name to the hash of
// the spec a new container of that role would be created from.
func Plan(cfg *appconfig.Config, host, version, imageID string, hashes map[string]string, existing []docker.Container) []RolePlan {
	var plans []RolePlan
	for _, role := range cfg.Roles {
		if !slices.Contains(role.Hosts, host) {
			continue
		}
		plans = append(plans, planRole(cfg, role, version, imageID, hashes[role.Name], existing))
	}
	return plans
}

func planRole(cfg *appconfig.Config, role appconfig.Role, version, imageID, hash string, existing []docker.Container) RolePlan {
	p := RolePlan{Role: role, Name: ContainerName(cfg.App, role.Name, cfg.Destination, version)}

	var mine []docker.Container
	for _, c := range existing {
		if c.Labels["service"] == cfg.App && c.Labels["role"] == role.Name && c.Labels["destination"] == cfg.Destination {
			mine = append(mine, c)
		}
	}
	slices.SortStableFunc(mine, func(a, b docker.Container) int {
		if d := a.Created.Compare(b.Created); d != 0 {
			return d
		}
		return cmp.Compare(a.Name, b.Name)
	})

	var stopped []docker.Container
	for _, c := range mine {
		if c.Name == p.Name {
			// A container without the label predates it and is kept.
			if c.State == "running" && c.ImageID == imageID &&
				(c.Labels[SpecHashLabel] == "" || c.Labels[SpecHashLabel] == hash) {
				p.Keep = true
				continue
			}
			p.Rename = &c
		}
		if c.State == "running" {
			p.Stop = append(p.Stop, c)
		} else {
			stopped = append(stopped, c)
		}
	}

	// Newest first: the first keepStopped of stopped-or-about-to-stop stay.
	retained := 0
	all := append(slices.Clone(stopped), p.Stop...)
	slices.SortStableFunc(all, func(a, b docker.Container) int {
		if d := b.Created.Compare(a.Created); d != 0 {
			return d
		}
		return cmp.Compare(b.Name, a.Name)
	})
	for _, c := range all {
		if retained < keepStopped {
			retained++
			continue
		}
		if c.State != "running" {
			p.Prune = append(p.Prune, c)
		}
	}
	slices.Reverse(p.Prune)
	return p
}
