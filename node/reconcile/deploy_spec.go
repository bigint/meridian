package reconcile

import (
	"encoding/json/v2"
	"maps"
	"math"
	"net/netip"
	"slices"
	"time"

	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/network"
	"github.com/bigint/meridian/proto"
	"github.com/google/uuid"
)

const deploySpecHashLabel = "meridian.spec.hash"

// Far more than any app needs, far fewer than it takes to starve the host.
const deployPidsLimit int64 = 4096

// Raw sockets would let an app forge ARP on the shared bridge and pose as the proxy or tunnel
// connector.
var deployCapDrop = []string{"NET_RAW"}

// unitTarget is what a unit deploys: its app, its image's version and the image to run.
type unitTarget struct {
	Unit      *proto.Unit
	App       string
	Version   string
	Reference string
}

func newUnitTarget(unit *proto.Unit) unitTarget {
	image := proto.ParseImageRef(unit.Image)
	return unitTarget{
		Unit:      unit,
		App:       proto.AppName(unit.Service),
		Version:   image.Tag,
		Reference: image.Pinned(),
	}
}

func (t unitTarget) ContainerName() string {
	return proto.ContainerName(t.App, t.Version)
}

func (t unitTarget) Routed() bool {
	return len(t.Unit.Domains) > 0
}

func (t unitTarget) HealthPath() *string {
	return t.Unit.HealthPath
}

func (t unitTarget) HealthTimeout() time.Duration {
	return time.Duration(t.Unit.HealthTimeout) * time.Second
}

// limits leaves out a CPU limit Docker would refuse: one above the host's CPUs; one equal to them
// limits nothing. hostCPUs is 0 when unknown.
func (t unitTarget) limits(hostCPUs int64) docker.Limits {
	unit := t.Unit
	memory := int64(unit.MemoryMiB) << 20
	pids := deployPidsLimit
	limits := docker.Limits{Memory: &memory, Pids: &pids}
	nanoCPUs := int64(unit.CPUMillicores) * 1_000_000
	if hostCPUs == 0 || nanoCPUs < saturatingMul(hostCPUs, 1_000_000_000) {
		limits.NanoCPUs = &nanoCPUs
	}
	return limits
}

func saturatingMul(a, b int64) int64 {
	if a == 0 || b == 0 {
		return 0
	}
	product := a * b
	if product/b != a {
		if (a > 0) == (b > 0) {
			return math.MaxInt64
		}
		return math.MinInt64
	}
	return product
}

func (t unitTarget) HasVolume() bool {
	return t.Unit.Volume != nil
}

func (t unitTarget) Volume() (string, bool) {
	if t.Unit.VolumeID == nil {
		return "", false
	}
	return proto.VolumeName(*t.Unit.VolumeID), true
}

func (t unitTarget) Spec(dns *netip.Addr, hostCPUs int64) docker.Spec {
	unit := t.Unit
	labels := map[string]string{
		proto.AppLabel:          t.App,
		proto.VersionLabel:      t.Version,
		proto.ProjectIDLabel:    unit.Project.String(),
		proto.ServiceIDLabel:    unit.Service.String(),
		proto.DeploymentIDLabel: unit.Deployment.String(),
	}
	// Sorted, so the same variables make the same spec.
	env := make([]string, 0, len(unit.Env))
	for _, key := range slices.Sorted(maps.Keys(unit.Env)) {
		env = append(env, key+"="+unit.Env[key])
	}
	var binds []string
	if volume, ok := t.Volume(); ok && unit.Volume != nil {
		binds = append(binds, volume+":"+*unit.Volume)
	}
	var servers []netip.Addr
	if dns != nil {
		servers = append(servers, *dns)
	}
	spec := docker.Spec{
		Image: t.Reference,
		// A start command replaces the image's entrypoint as well as its command: an entrypoint
		// such as Railpack's `bash -c` would run only the first word of it.
		Entrypoint:  unit.Command,
		Env:         env,
		Binds:       binds,
		Network:     network.Network,
		DNS:         servers,
		Restart:     deployRestart(unit.Restart),
		CapDrop:     append([]string(nil), deployCapDrop...),
		Limits:      t.limits(hostCPUs),
		Healthcheck: true,
	}
	labels[deploySpecHashLabel] = deploySpecHash(spec, unit)
	spec.Labels = labels
	return spec
}

func deployRestart(restart proto.Restart) docker.Restart {
	switch restart.Policy {
	case proto.RestartPolicyAlways:
		return docker.Restart{Policy: docker.RestartAlways}
	case proto.RestartPolicyOnFailure:
		return docker.Restart{Policy: docker.RestartOnFailure, MaxRetries: restart.MaxRetries}
	}
	return docker.Restart{Policy: docker.RestartNo}
}

// deploySpecHash tells whether a container runs the spec a unit wants now. It includes secret
// values, so only the hash is kept.
func deploySpecHash(spec docker.Spec, unit *proto.Unit) string {
	identity := struct {
		Image      string
		Entrypoint []string
		Env        []string
		Binds      []string
		Network    string
		DNS        []netip.Addr
		Restart    docker.Restart
		CapDrop    []string
		Limits     docker.Limits
		Project    uuid.UUID
		Service    uuid.UUID
		Deployment uuid.UUID
	}{
		Image:      spec.Image,
		Entrypoint: spec.Entrypoint,
		Env:        spec.Env,
		Binds:      spec.Binds,
		Network:    spec.Network,
		DNS:        spec.DNS,
		Restart:    spec.Restart,
		CapDrop:    spec.CapDrop,
		Limits:     spec.Limits,
		Project:    unit.Project,
		Service:    unit.Service,
		Deployment: unit.Deployment,
	}
	// Strings, numbers, addresses and ids always encode.
	encoded, _ := json.Marshal(identity)
	return proto.SHA256Hex(encoded)
}
