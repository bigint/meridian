package reconcile

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/bigint/meridian/node/dns"
	"github.com/bigint/meridian/node/docker"
	"github.com/bigint/meridian/node/network"
	"github.com/bigint/meridian/proto"
)

// events is what the fakes were asked to do, in order.
type events struct {
	mu   sync.Mutex
	list []string
}

func (e *events) add(format string, args ...any) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.list = append(e.list, fmt.Sprintf(format, args...))
}

func (e *events) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.list)
}

// at is where the first event with the prefix is; -1 for none.
func (e *events) at(prefix string) int {
	return slices.IndexFunc(e.all(), func(event string) bool { return strings.HasPrefix(event, prefix) })
}

type fakeContainer struct {
	ID, Name, Image, State, Network, Address string
	Labels, Sysctls                          map[string]string
	Env                                      []string
	Memory                                   int64
	Created                                  int64
	Started                                  time.Time
	Volumes                                  map[string]string
}

// fakeDocker answers what the node asks of Docker, from memory. An image's id is its reference's.
type fakeDocker struct {
	*events
	mu         sync.Mutex
	containers []*fakeContainer
	made       int
	memory     int64
	unused     []string
	// started runs as a container starts.
	started func(*fakeContainer)
	archive func(http.ResponseWriter, *http.Request)
	df      func(http.ResponseWriter, *http.Request)
}

func (d *fakeDocker) find(name string) *fakeContainer {
	for _, container := range d.containers {
		if container.Name == name || strings.HasPrefix(container.ID, name) {
			return container
		}
	}
	return nil
}

func (d *fakeDocker) add(container fakeContainer) *fakeContainer {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.made++
	container.ID = fmt.Sprintf("%012d%052d", d.made, d.made)
	if container.Created == 0 {
		container.Created = int64(d.made)
	}
	if container.Address == "" && container.Network == network.Network {
		container.Address = fmt.Sprintf("10.0.4.%d", d.made+1)
	}
	if container.State == "running" {
		container.Started = time.Now()
	}
	d.containers = append(d.containers, &container)
	return &container
}

func (d *fakeDocker) named(name string) *fakeContainer {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.find(name)
}

func (d *fakeDocker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if cut := strings.Index(path, "/v1."); cut == 0 {
		path = path[1+strings.Index(path[1:], "/"):]
	}
	answer := func(status int, value any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if value != nil {
			_ = json.MarshalWrite(w, value)
		}
	}
	refuse := func(status int) { answer(status, map[string]string{"message": "no"}) }
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case path == "/_ping":
		w.Header().Set("Api-Version", "1.47")
		return
	case path == "/info":
		answer(http.StatusOK, map[string]any{"NCPU": 4, "MemTotal": d.memory})
		return
	case path == "/system/df":
		d.df(w, r)
		return
	case path == "/images/create":
		d.events.add("pull %s:%s", r.FormValue("fromImage"), r.FormValue("tag"))
		return
	case path == "/images/json":
		images := []map[string]any{}
		for _, image := range d.unused {
			images = append(images, map[string]any{"Id": image})
		}
		answer(http.StatusOK, images)
		return
	case parts[0] == "images" && r.Method == http.MethodDelete:
		d.events.add("rmi %s", strings.Join(parts[1:], "/"))
		answer(http.StatusOK, []any{})
		return
	case parts[0] == "images":
		answer(http.StatusOK, map[string]any{"Id": strings.Join(parts[1:len(parts)-1], "/")})
		return
	case parts[0] == "volumes":
		if r.Method == http.MethodDelete {
			d.events.add("rm volume %s", parts[1])
		}
		answer(http.StatusOK, map[string]any{"Name": parts[len(parts)-1]})
		return
	case path == "/containers/create":
		var made struct {
			Image      string
			Env        []string
			Labels     map[string]string
			HostConfig struct {
				NetworkMode string
				Memory      int64
				Binds       []string
				Sysctls     map[string]string
			}
		}
		if err := json.UnmarshalRead(r.Body, &made); err != nil {
			refuse(http.StatusBadRequest)
			return
		}
		name := r.FormValue("name")
		if d.named(name) != nil {
			refuse(http.StatusConflict)
			return
		}
		container := d.add(fakeContainer{
			Name: name, Image: made.Image, State: "created", Network: made.HostConfig.NetworkMode,
			Labels: made.Labels, Env: made.Env, Memory: made.HostConfig.Memory, Sysctls: made.HostConfig.Sysctls,
		})
		d.events.add("create %s", name)
		answer(http.StatusCreated, map[string]string{"Id": container.ID})
		return
	case path == "/containers/json":
		var filters struct {
			Label  map[string]bool `json:"label"`
			Volume map[string]bool `json:"volume"`
		}
		_ = json.Unmarshal([]byte(r.FormValue("filters")), &filters)
		d.mu.Lock()
		defer d.mu.Unlock()
		listed := []map[string]any{}
		for _, container := range d.containers {
			matches := true
			for label := range filters.Label {
				key, value, exact := strings.Cut(label, "=")
				have, ok := container.Labels[key]
				matches = matches && ok && (!exact || have == value)
			}
			for volume := range filters.Volume {
				_, mounts := container.Volumes[volume]
				matches = matches && mounts
			}
			if !matches {
				continue
			}
			listed = append(listed, map[string]any{
				"Id": container.ID, "Names": []string{"/" + container.Name}, "ImageID": container.Image,
				"State": container.State, "Labels": container.Labels, "Created": container.Created,
				"NetworkSettings": map[string]any{"Networks": container.networks()},
			})
		}
		answer(http.StatusOK, listed)
		return
	}
	if parts[0] != "containers" {
		refuse(http.StatusNotFound)
		return
	}

	name, _ := url.PathUnescape(parts[1])
	d.mu.Lock()
	container := d.find(name)
	if container == nil {
		d.mu.Unlock()
		refuse(http.StatusNotFound)
		return
	}
	defer d.mu.Unlock()
	if r.Method == http.MethodDelete {
		d.events.add("rm %s", container.Name)
		d.containers = slices.DeleteFunc(d.containers, func(one *fakeContainer) bool { return one == container })
		w.WriteHeader(http.StatusNoContent)
		return
	}
	switch parts[2] {
	case "json":
		mounts := []map[string]any{}
		for volume, at := range container.Volumes {
			mounts = append(mounts, map[string]any{"Name": volume, "Destination": at})
		}
		answer(http.StatusOK, map[string]any{
			"Id": container.ID, "Name": "/" + container.Name, "Image": container.Image,
			"State":           map[string]any{"Status": container.State, "StartedAt": container.Started.Format(time.RFC3339Nano)},
			"Config":          map[string]any{"Image": container.Image, "Labels": container.Labels},
			"HostConfig":      map[string]any{"NetworkMode": container.Network},
			"NetworkSettings": map[string]any{"Networks": container.networks()},
			"Mounts":          mounts,
		})
	case "start":
		container.State = "running"
		container.Started = time.Now()
		d.events.add("start %s", container.Name)
		if d.started != nil {
			d.started(container)
		}
		w.WriteHeader(http.StatusNoContent)
	case "stop":
		container.State = "exited"
		d.events.add("stop %s", container.Name)
		w.WriteHeader(http.StatusNoContent)
	case "rename":
		d.events.add("rename %s %s", container.Name, r.FormValue("name"))
		container.Name = r.FormValue("name")
		w.WriteHeader(http.StatusNoContent)
	case "update":
		answer(http.StatusOK, map[string]any{})
	case "archive":
		d.archive(w, r)
	default:
		refuse(http.StatusNotFound)
	}
}

func (c *fakeContainer) networks() map[string]any {
	if c.Network != network.Network || c.State != "running" {
		return map[string]any{}
	}
	return map[string]any{network.Network: map[string]any{"IPAddress": c.Address}}
}

// fakeProxy is the control socket of meridian-proxy.
type fakeProxy struct {
	*events
	mu       sync.Mutex
	services map[string]string
	instance string
	// A proxy that takes calls and never answers any.
	hung bool
	// What setting the peering answers.
	peering int
	held    []proto.CertRef
}

func (p *fakeProxy) set(change func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	change()
}

func (p *fakeProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	hung := p.hung
	p.mu.Unlock()
	if hung {
		<-r.Context().Done()
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	answer := func(value any) { _ = json.MarshalWrite(w, value) }
	name := filepath.Base(r.URL.Path)
	switch r.Method + " /" + strings.Split(r.URL.Path, "/")[1] {
	case "GET /services":
		services := []proto.Service{}
		for name, target := range p.services {
			services = append(services, proto.Service{Name: name, Target: target})
		}
		answer(services)
	case "PUT /services":
		var request proto.DeployRequest
		_ = json.UnmarshalRead(r.Body, &request)
		p.services[name] = request.Target
		p.events.add("route %s", name)
		answer(map[string]any{})
	case "DELETE /services":
		if _, ok := p.services[name]; !ok {
			w.WriteHeader(http.StatusNotFound)
			answer(proto.ErrorBody{Error: "no such service"})
			return
		}
		delete(p.services, name)
		p.events.add("unroute %s", name)
		answer(map[string]any{})
	case "GET /instance":
		answer(p.instance)
	case "PUT /peering":
		p.events.add("peering")
		if p.peering != 0 {
			w.WriteHeader(p.peering)
			answer(proto.ErrorBody{Error: "set but not persisted"})
			return
		}
		answer(map[string]any{})
	case "GET /certificates":
		answer(append([]proto.CertRef{}, p.held...))
	case "PUT /certificates":
		var certificate proto.Certificate
		_ = json.UnmarshalRead(r.Body, &certificate)
		p.held = append(p.held, proto.CertRef{Name: certificate.Name, Serial: certificate.Serial})
		p.events.add("certificate %s", certificate.Name)
		answer(map[string]any{})
	}
}

// fakeMeridian takes reports, and gives certificates and volumes.
type fakeMeridian struct {
	*events
	take func(http.ResponseWriter, *http.Request)
}

func (m *fakeMeridian) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == proto.ReportsPath:
		var report proto.Report
		_ = json.UnmarshalRead(r.Body, &report)
		for _, unit := range report.Units {
			address := ""
			if unit.Address != nil {
				address = *unit.Address
			}
			m.events.add("report %s %s %s", unit.Key, unit.Status, address)
		}
	case strings.HasPrefix(r.URL.Path, proto.CertificatesPath):
		_ = json.MarshalWrite(w, proto.Certificate{Name: strings.TrimPrefix(r.URL.Path, proto.CertificatesPath), Serial: "1"})
	default:
		m.take(w, r)
	}
}

// world is a node among fakes, on no private network yet.
type world struct {
	*events
	node     *node
	docker   *fakeDocker
	proxy    *fakeProxy
	meridian *fakeMeridian
}

func newWorld(t *testing.T) *world {
	t.Helper()
	// A socket's path may be 104 bytes at most, which t.TempDir's may pass.
	dir, err := os.MkdirTemp("/tmp", "mrdn")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	happened := &events{}
	w := &world{
		events:   happened,
		docker:   &fakeDocker{events: happened, memory: 8 << 30},
		proxy:    &fakeProxy{events: happened, services: map[string]string{}},
		meridian: &fakeMeridian{events: happened},
	}
	// A proxy that starts takes the control socket.
	w.docker.started = func(container *fakeContainer) {
		for _, env := range container.Env {
			if instance, ok := strings.CutPrefix(env, proto.InstanceEnv+"="); ok {
				w.proxy.set(func() { w.proxy.instance, w.proxy.hung = instance, false })
			}
		}
	}
	at := func(name string, handler http.Handler) string {
		path := filepath.Join(dir, name)
		listener, err := net.Listen("unix", path)
		if err != nil {
			t.Fatal(err)
		}
		server := &http.Server{Handler: handler}
		go func() { _ = server.Serve(listener) }()
		t.Cleanup(func() { server.Close() })
		return path
	}
	engine, err := docker.ConnectAt(t.Context(), at("docker", w.docker))
	if err != nil {
		t.Fatal(err)
	}
	socket := proto.ControlSocket
	proto.ControlSocket = at("proxy", w.proxy)
	t.Cleanup(func() { proto.ControlSocket = socket })
	front := httptest.NewServer(w.meridian)
	t.Cleanup(front.Close)
	address, _ := url.Parse(front.URL)
	config := proto.Config{URL: address}

	shutdown, stop := context.WithCancel(context.Background())
	t.Cleanup(stop)
	node := &node{
		API: &meridianAPI{
			Meridian: proto.NewMeridian(config, "test", 5*time.Second),
			Transfer: proto.NewMeridian(config, "test", 0),
		},
		Engine:         engine,
		Firewall:       network.NewFirewall(shutdown),
		DNS:            dns.NewResolver("node", shutdown),
		VolumesDropped: map[uuid.UUID]struct{}{},
		VolumesKept:    map[uuid.UUID]string{},
		SweepAt:        time.Now().Add(sweepFirst),
		Prober:         NewProber(),
		ProxyImage:     "proxy:2",
		Shutdown:       shutdown,
		Store:          &stateStore{Path: filepath.Join(dir, "state.json")},
		OfflineStore:   &stateStore{Path: filepath.Join(dir, "state.json.offline")},
		// Its rules need Linux.
		FirewallApplied: &firewallApplied{At: time.Now()},
	}
	node.State.ensure()
	w.node = node

	settle, handOver := deploySettle, deployHandOver
	deploySettle, deployHandOver = time.Millisecond, time.Millisecond
	t.Cleanup(func() { deploySettle, deployHandOver = settle, handOver })
	return w
}

// proxyRuns has the proxy up, with its holder.
func (w *world) proxyRuns(image string) *fakeContainer {
	spec := proxyHolderSpec(image, nil)
	holder := w.docker.add(fakeContainer{Name: proxyHolderName, Image: image, State: "running", Network: network.Network, Labels: spec.Labels})
	return w.docker.add(fakeContainer{Name: proto.ProxyName, Image: image, State: "running", Network: "container:" + holder.ID})
}

func (w *world) runs(unit *proto.Unit, version string) *fakeContainer {
	app := proto.AppName(unit.Service)
	return w.docker.add(fakeContainer{
		Name: proto.ContainerName(app, version), Image: "app:" + version, State: "running", Network: network.Network,
		Labels: map[string]string{
			proto.AppLabel: app, proto.VersionLabel: version,
			proto.ProjectIDLabel: unit.Project.String(), proto.ServiceIDLabel: unit.Service.String(),
		},
	})
}

func aUnit(project uuid.UUID, version string) proto.Unit {
	service := uuid.New()
	return proto.Unit{
		Key: proto.AppName(service) + "-1", Service: service, Project: project, Deployment: uuid.New(),
		Image: "app:" + version, Fingerprint: version, HealthTimeout: 5, MemoryMiB: 64, CPUMillicores: 100,
		PrivateDomain: "app",
	}
}

func gateway() *netip.Addr {
	address := netip.MustParseAddr("10.0.4.1")
	return &address
}

func contextStop(w *world) (context.Context, context.CancelFunc) {
	return context.WithCancel(w.node.Shutdown)
}
