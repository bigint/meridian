// Package deploy holds Kaji's deploy logic. This file and plan.go are pure:
// they decide what to do on a host and never touch it.
package deploy

// Service is Torii's service name for a role: <app>-<role>.
func Service(app, role string) string { return app + "-" + role }

// ContainerName is <app>-<role>-<version>. Meridian's agent derives the
// version from this prefix, so the format is a contract.
func ContainerName(app, role, version string) string {
	return Service(app, role) + "-" + version
}

// SpecHashLabel holds the hash of the spec an app container was created from,
// so a later deploy can tell whether its env or anything else changed.
const SpecHashLabel = "meridian.spec.hash"

// Labels returns a fresh label set for an app container.
func Labels(app, role, version string) map[string]string {
	return map[string]string{
		"service":          app,
		"role":             role,
		"meridian.version": version,
	}
}

// LockName is the name of the container that holds the deploy lock.
func LockName(app string) string { return "kaji-lock-" + app }
