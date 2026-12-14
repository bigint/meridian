package reconcile

import (
	"cmp"
	"slices"

	"github.com/bigint/meridian/node/docker"
)

// Old containers a deploy keeps, newest first, counting the one it replaces: that one, so a node can
// go back to it without the registry. Each keeps its image on disk.
const deployKeepOld = 1

// unitPlan is what a deploy does with a unit's containers.
type unitPlan struct {
	// The running container that already is what's wanted.
	Keep   *string
	Rename *docker.Summary
	Stop   []docker.Summary
	Prune  []docker.Summary
}

func deployPlan(name string, imageID string, hash string, existing []docker.Summary) unitPlan {
	existing = slices.Clone(existing)
	slices.SortStableFunc(existing, func(a, b docker.Summary) int {
		return cmp.Or(cmp.Compare(a.Created, b.Created), cmp.Compare(a.Name, b.Name))
	})

	var plan unitPlan
	var stopped []docker.Summary
	for _, container := range existing {
		if container.Name == name {
			have, labelled := container.Labels[deploySpecHashLabel]
			sameSpec := labelled && have == hash
			if container.State == docker.StateRunning && container.ImageID == imageID && sameSpec {
				id := container.ID
				plan.Keep = &id
				continue
			}
			renamed := container
			plan.Rename = &renamed
		}
		if container.State == docker.StateRunning {
			plan.Stop = append(plan.Stop, container)
		} else {
			stopped = append(stopped, container)
		}
	}

	byAge := append(stopped, plan.Stop...)
	slices.SortStableFunc(byAge, func(a, b docker.Summary) int {
		return cmp.Or(cmp.Compare(b.Created, a.Created), cmp.Compare(b.Name, a.Name))
	})
	var prune []docker.Summary
	for index, container := range byAge {
		if index < deployKeepOld || container.State == docker.StateRunning {
			continue
		}
		prune = append(prune, container)
	}
	slices.Reverse(prune)
	plan.Prune = prune
	return plan
}
