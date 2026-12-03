package docker

import (
	"errors"
	"time"
)

var (
	// ErrNotFound is returned when the container (or exec) does not exist.
	ErrNotFound = errors.New("not found")
	// ErrNameTaken is returned when a container name is already in use.
	ErrNameTaken = errors.New("name already in use")
)

// Container is what Kaji needs to know about a container.
type Container struct {
	ID, Name, Image, ImageID string
	// State is Docker's state: "running", "exited", "created", ...
	State string
	// Health is "healthy", "unhealthy" or "starting"; empty without a health check.
	Health  string
	Labels  map[string]string
	Created time.Time
	// AutoRemove is docker run --rm: Docker removes the container when it
	// stops. Only Inspect fills it.
	AutoRemove bool
	// Addresses is the container's IP on each network it is on, by network
	// name. Only Inspect fills it.
	Addresses map[string]string
}

// ContainerSpec describes a container to create.
type ContainerSpec struct {
	Image string
	// Cmd overrides the image's command; nil keeps it.
	Cmd []string
	// Env entries are "KEY=value".
	Env    []string
	Labels map[string]string
	// Volumes are "name_or_path:/container/path[:ro]", passed to Docker as is.
	Volumes []string
	// Ports are "[host_ip:]host_port:container_port[/tcp|/udp]".
	Ports   []string
	Network string
	// Restart is a restart policy as docker run --restart takes it ("no",
	// "always", "on-failure:10"); empty means "unless-stopped".
	Restart string
}

// RegistryAuth is the credential for pulling from a private registry.
type RegistryAuth struct {
	Server, Username, Password string
}
