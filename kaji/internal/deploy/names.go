// Package deploy holds Kaji's deploy logic. This file and plan.go are pure:
// they decide what to do on a host and never touch it.
package deploy

// Service is Torii's service name for a role: <app>-<role>[-<destination>].
func Service(app, role, destination string) string {
	s := app + "-" + role
	if destination != "" {
		s += "-" + destination
	}
	return s
}

// ContainerName is <app>-<role>[-<destination>]-<version>. Meridian's agent
// derives the version from this prefix, so the format is a contract.
func ContainerName(app, role, destination, version string) string {
	return Service(app, role, destination) + "-" + version
}

// SpecHashLabel holds the hash of the spec an app container was created from,
// so a later deploy can tell whether its env or anything else changed.
const SpecHashLabel = "meridian.spec.hash"

// Labels returns a fresh label set for an app container. destination is the
// empty string when there is none.
func Labels(app, role, destination, version string) map[string]string {
	return map[string]string{
		"service":          app,
		"role":             role,
		"destination":      destination,
		"meridian.version": version,
	}
}

// LockName is the name of the container that holds the deploy lock.
func LockName(app, destination string) string {
	s := "kaji-lock-" + app
	if destination != "" {
		s += "-" + destination
	}
	return s
}
