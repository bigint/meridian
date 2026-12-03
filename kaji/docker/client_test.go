package docker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type recorded struct {
	Method, Path, RawQuery string
	Header                 http.Header
	Body                   []byte
}

type fake struct {
	mu   sync.Mutex
	reqs []recorded

	daemon string // API version the daemon reports; "" means 1.41
	pings  int    // unversioned pings (version negotiation)
}

func (f *fake) daemonVersion() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.daemon == "" {
		return "1.41"
	}
	return f.daemon
}

func (f *fake) last() recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reqs[len(f.reqs)-1]
}

func (f *fake) all() []recorded {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recorded(nil), f.reqs...)
}

// newClient serves h over a unix socket and returns a client dialing it.
func newClient(t *testing.T, h http.HandlerFunc) (*Client, *fake) {
	t.Helper()
	return newClientTimeout(t, callTimeout, h)
}

func newClientTimeout(t *testing.T, headerTimeout time.Duration, h http.HandlerFunc) (*Client, *fake) {
	t.Helper()
	dir, err := os.MkdirTemp("", "d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_ping" {
			// Version negotiation: an Engine 20.10 daemon. Not recorded, so
			// tests see only the calls under test.
			f.mu.Lock()
			f.pings++
			f.mu.Unlock()
			w.Header().Set("Api-Version", f.daemonVersion())
			io.WriteString(w, "OK")
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.reqs = append(f.reqs, recorded{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone(), b})
		f.mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(b))
		h(w, r)
	}))
	srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	return newWithHeaderTimeout(func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	}, headerTimeout), f
}

func reply(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	io.WriteString(w, body)
}

func TestPing(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) { reply(w, 200, "OK") })
	if err := c.Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := f.last(); got.Method != "GET" || got.Path != "/v1.41/_ping" {
		t.Fatalf("request = %+v", got)
	}
}

func TestPullSendsAuth(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `{"status":"Pulling from bigint/app","id":"latest"}`+"\n"+`{"errorDetail":{"message":"denied"},"error":"denied"}`+"\n")
	})
	err := c.Pull(context.Background(), "ghcr.io/bigint/app:v1", &RegistryAuth{Server: "ghcr.io", Username: "u", Password: "p"})
	if err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("err = %v", err)
	}
	got := f.last()
	if got.Method != "POST" || got.Path != "/v1.41/images/create" {
		t.Fatalf("request = %+v", got)
	}
	if q := got.RawQuery; !strings.Contains(q, "fromImage=ghcr.io%2Fbigint%2Fapp") || !strings.Contains(q, "tag=v1") {
		t.Fatalf("query = %q", q)
	}
	raw, err := base64.URLEncoding.DecodeString(padB64(got.Header.Get("X-Registry-Auth")))
	if err != nil {
		t.Fatal(err)
	}
	var a map[string]string
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	if a["username"] != "u" || a["password"] != "p" || a["serveraddress"] != "ghcr.io" {
		t.Fatalf("auth = %v", a)
	}
}

func padB64(s string) string {
	for len(s)%4 != 0 {
		s += "="
	}
	return s
}

func TestPullNoAuthDefaultTagAndSuccess(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `{"status":"Pulling from library/redis"}`+"\n"+`{"status":"Status: Downloaded newer image"}`+"\n")
	})
	if err := c.Pull(context.Background(), "localhost:5000/redis", nil); err != nil {
		t.Fatal(err)
	}
	got := f.last()
	if _, ok := got.Header["X-Registry-Auth"]; ok {
		t.Fatal("auth header sent without auth")
	}
	if !strings.Contains(got.RawQuery, "tag=latest") || !strings.Contains(got.RawQuery, "fromImage=localhost%3A5000%2Fredis") {
		t.Fatalf("query = %q", got.RawQuery)
	}
}

func TestPullHTTPError(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 404, `{"message":"pull access denied for x"}`)
	})
	err := c.Pull(context.Background(), "x:1", nil)
	// The error names the image: a deploy pulls more than one (Torii's too).
	if err == nil || !strings.Contains(err.Error(), "pull access denied") || !strings.Contains(err.Error(), "pull x:1") {
		t.Fatalf("err = %v", err)
	}
}

func TestImageID(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `{"Id":"sha256:abc123","RepoTags":["ghcr.io/bigint/app:v1"]}`)
	})
	id, err := c.ImageID(context.Background(), "ghcr.io/bigint/app:v1")
	if err != nil || id != "sha256:abc123" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	if p := f.last().Path; p != "/v1.41/images/ghcr.io/bigint/app:v1/json" {
		t.Fatalf("path = %q", p)
	}
}

func TestCreateConflict(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 409, `{"message":"Conflict. The container name \"/shop-web-v1\" is already in use"}`)
	})
	_, err := c.Create(context.Background(), "shop-web-v1", ContainerSpec{Image: "x"})
	if !errors.Is(err, ErrNameTaken) {
		t.Fatalf("err = %v", err)
	}
}

func TestCreateSpec(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 201, `{"Id":"deadbeef","Warnings":[]}`)
	})
	id, err := c.Create(context.Background(), "shop-web-v1", ContainerSpec{
		Image:   "ghcr.io/bigint/shop:v1",
		Env:     []string{"A=b"},
		Labels:  map[string]string{"service": "shop"},
		Volumes: []string{"data:/var/lib/data", "/etc/x:/etc/x:ro"},
		Ports:   []string{"127.0.0.1:5432:5432", "8080:80/udp", "9000:9000"},
		Network: "meridian",
	})
	if err != nil || id != "deadbeef" {
		t.Fatalf("id=%q err=%v", id, err)
	}
	got := f.last()
	if got.Method != "POST" || got.Path != "/v1.41/containers/create" || got.RawQuery != "name=shop-web-v1" {
		t.Fatalf("request = %+v", got)
	}
	var b struct {
		Image        string
		Cmd          []string
		Env          []string
		Labels       map[string]string
		ExposedPorts map[string]struct{}
		HostConfig   struct {
			Binds         []string
			NetworkMode   string
			RestartPolicy struct{ Name string }
			PortBindings  map[string][]struct{ HostIp, HostPort string }
			LogConfig     struct {
				Type   string
				Config map[string]string
			}
		}
		NetworkingConfig struct {
			EndpointsConfig map[string]json.RawMessage
		}
	}
	if err := json.Unmarshal(got.Body, &b); err != nil {
		t.Fatal(err)
	}
	if b.Image != "ghcr.io/bigint/shop:v1" || b.Cmd != nil || b.Env[0] != "A=b" || b.Labels["service"] != "shop" {
		t.Fatalf("body = %s", got.Body)
	}
	if b.HostConfig.RestartPolicy.Name != "unless-stopped" {
		t.Fatalf("restart = %q", b.HostConfig.RestartPolicy.Name)
	}
	if len(b.HostConfig.Binds) != 2 || b.HostConfig.Binds[1] != "/etc/x:/etc/x:ro" {
		t.Fatalf("binds = %v", b.HostConfig.Binds)
	}
	pb := b.HostConfig.PortBindings["5432/tcp"]
	if len(pb) != 1 || pb[0].HostIp != "127.0.0.1" || pb[0].HostPort != "5432" {
		t.Fatalf("5432 = %v", pb)
	}
	if pb := b.HostConfig.PortBindings["80/udp"]; len(pb) != 1 || pb[0].HostIp != "" || pb[0].HostPort != "8080" {
		t.Fatalf("80/udp = %v", pb)
	}
	if _, ok := b.ExposedPorts["9000/tcp"]; !ok {
		t.Fatalf("exposed = %v", b.ExposedPorts)
	}
	if b.HostConfig.NetworkMode != "meridian" {
		t.Fatalf("mode = %q", b.HostConfig.NetworkMode)
	}
	if lc := b.HostConfig.LogConfig; lc.Type != "json-file" || len(lc.Config) != 2 ||
		lc.Config["max-size"] != "10m" || lc.Config["max-file"] != "3" {
		t.Fatalf("log config = %+v", lc)
	}
	if _, ok := b.NetworkingConfig.EndpointsConfig["meridian"]; !ok {
		t.Fatalf("endpoints = %v", b.NetworkingConfig.EndpointsConfig)
	}
}

func TestCreateRestartAndCmd(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) { reply(w, 201, `{"Id":"x"}`) })
	if _, err := c.Create(context.Background(), "n", ContainerSpec{Image: "i", Cmd: []string{"sh", "-c", "true"}, Restart: "no"}); err != nil {
		t.Fatal(err)
	}
	var b struct {
		Cmd        []string
		HostConfig struct{ RestartPolicy struct{ Name string } }
	}
	json.Unmarshal(f.last().Body, &b)
	if b.HostConfig.RestartPolicy.Name != "no" || len(b.Cmd) != 3 {
		t.Fatalf("body = %s", f.last().Body)
	}

	if _, err := c.Create(context.Background(), "n", ContainerSpec{Image: "i", Restart: "on-failure:10"}); err != nil {
		t.Fatal(err)
	}
	var p struct {
		HostConfig struct {
			RestartPolicy struct {
				Name              string
				MaximumRetryCount int
			}
		}
	}
	json.Unmarshal(f.last().Body, &p)
	if rp := p.HostConfig.RestartPolicy; rp.Name != "on-failure" || rp.MaximumRetryCount != 10 {
		t.Fatalf("restart policy = %+v", rp)
	}
	if _, err := c.Create(context.Background(), "n", ContainerSpec{Image: "i", Restart: "on-failure:ten"}); err == nil {
		t.Fatal("a bad retry count was accepted")
	}
}

func TestCreateBadPortSendsNothing(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) { reply(w, 201, `{"Id":"x"}`) })
	for _, p := range []string{"80", "a:b:c:d", "x:80", "80:y", "1:2/sctp", "", "1.2.3.4::80", "70000:80"} {
		if _, err := c.Create(context.Background(), "n", ContainerSpec{Image: "i", Ports: []string{p}}); err == nil {
			t.Errorf("port %q accepted", p)
		}
	}
	if n := len(f.all()); n != 0 {
		t.Fatalf("%d requests sent", n)
	}
}

func TestEnsureNetwork(t *testing.T) {
	t.Run("exists", func(t *testing.T) {
		c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) { reply(w, 200, `{"Name":"meridian"}`) })
		if err := c.EnsureNetwork(context.Background(), "meridian", ""); err != nil {
			t.Fatal(err)
		}
		if n := len(f.all()); n != 1 {
			t.Fatalf("%d requests", n)
		}
	})
	t.Run("creates", func(t *testing.T) {
		c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				reply(w, 404, `{"message":"network meridian not found"}`)
				return
			}
			reply(w, 201, `{"Id":"n1"}`)
		})
		if err := c.EnsureNetwork(context.Background(), "meridian", ""); err != nil {
			t.Fatal(err)
		}
		got := f.last()
		var b struct{ Name, Driver string }
		json.Unmarshal(got.Body, &b)
		if got.Method != "POST" || got.Path != "/v1.41/networks/create" || b.Name != "meridian" || b.Driver != "bridge" {
			t.Fatalf("request = %+v %s", got, got.Body)
		}
	})
	t.Run("create race", func(t *testing.T) {
		c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				reply(w, 404, `{"message":"nope"}`)
				return
			}
			reply(w, 409, `{"message":"network with name meridian already exists"}`)
		})
		if err := c.EnsureNetwork(context.Background(), "meridian", ""); err != nil {
			t.Fatal(err)
		}
	})
}

func TestEnsureNetworkSubnet(t *testing.T) {
	t.Run("creates with the subnet", func(t *testing.T) {
		c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == "GET" {
				reply(w, 404, `{"message":"no"}`)
				return
			}
			reply(w, 201, `{"Id":"n1"}`)
		})
		if err := c.EnsureNetwork(context.Background(), "meridian", "10.211.3.0/24"); err != nil {
			t.Fatal(err)
		}
		var b struct {
			IPAM struct{ Config []struct{ Subnet string } }
		}
		json.Unmarshal(f.last().Body, &b)
		if len(b.IPAM.Config) != 1 || b.IPAM.Config[0].Subnet != "10.211.3.0/24" {
			t.Fatalf("body = %s", f.last().Body)
		}
	})
	t.Run("an existing network with that subnet", func(t *testing.T) {
		c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
			reply(w, 200, `{"Name":"meridian","IPAM":{"Config":[{"Subnet":"10.211.3.0/24"}]}}`)
		})
		if err := c.EnsureNetwork(context.Background(), "meridian", "10.211.3.0/24"); err != nil {
			t.Fatal(err)
		}
	})
}

func TestEnsureNetworkSubnetMismatch(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `{"Name":"meridian","IPAM":{"Config":[{"Subnet":"172.18.0.0/16"}]}}`)
	})
	err := c.EnsureNetwork(context.Background(), "meridian", "10.211.3.0/24")
	if err == nil || !strings.Contains(err.Error(), "172.18.0.0/16") || !strings.Contains(err.Error(), "10.211.3.0/24") {
		t.Fatalf("err = %v", err)
	}
}

func TestStartStopRemoveRename(t *testing.T) {
	status := 204
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) { reply(w, status, "") })
	ctx := context.Background()
	if err := c.Start(ctx, "abc"); err != nil {
		t.Fatal(err)
	}
	if g := f.last(); g.Method != "POST" || g.Path != "/v1.41/containers/abc/start" {
		t.Fatalf("%+v", g)
	}
	status = 304
	if err := c.Start(ctx, "abc"); err != nil {
		t.Fatalf("start 304: %v", err)
	}
	if err := c.Stop(ctx, "abc", 30*time.Second); err != nil {
		t.Fatalf("stop 304: %v", err)
	}
	if g := f.last(); g.Path != "/v1.41/containers/abc/stop" || g.RawQuery != "t=30" {
		t.Fatalf("%+v", g)
	}
	status = 204
	if err := c.Remove(ctx, "abc"); err != nil {
		t.Fatal(err)
	}
	if g := f.last(); g.Method != "DELETE" || g.Path != "/v1.41/containers/abc" || g.RawQuery != "force=1" {
		t.Fatalf("%+v", g)
	}
	status = 404
	if err := c.Remove(ctx, "abc"); err != nil {
		t.Fatalf("remove 404: %v", err)
	}
	status = 204
	if err := c.Rename(ctx, "abc", "new name"); err != nil {
		t.Fatal(err)
	}
	if g := f.last(); g.Path != "/v1.41/containers/abc/rename" || g.RawQuery != "name=new+name" {
		t.Fatalf("%+v", g)
	}
	status = 409
	if err := c.Rename(ctx, "abc", "n"); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("rename 409: %v", err)
	}
	status = 404
	if err := c.Start(ctx, "abc"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("start 404: %v", err)
	}
}

func TestErrorIncludesMessage(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 500, `{"message":"driver failed"}`)
	})
	err := c.Start(context.Background(), "abc")
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{"POST", "/containers/abc/start", "driver failed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q missing %q", err, want)
		}
	}
}

const inspectFixture = `{
 "Id":"8dfafdbc3a40",
 "Created":"2026-12-01T10:20:30.123456789Z",
 "Name":"/shop-web-v1",
 "Image":"sha256:b0c1",
 "State":{"Status":"running","Running":true,"Health":{"Status":"healthy","FailingStreak":0}},
 "Config":{"Image":"ghcr.io/bigint/shop:v1","Labels":{"service":"shop","role":"web"}}
}`

func TestInspect(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) { reply(w, 200, inspectFixture) })
	got, err := c.Inspect(context.Background(), "shop-web-v1")
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 1, 10, 20, 30, 123456789, time.UTC)
	if got.ID != "8dfafdbc3a40" || got.Name != "shop-web-v1" || got.Image != "ghcr.io/bigint/shop:v1" ||
		got.ImageID != "sha256:b0c1" || got.State != "running" || got.Health != "healthy" ||
		got.Labels["role"] != "web" || !got.Created.Equal(want) {
		t.Fatalf("got = %+v", got)
	}
	if p := f.last().Path; p != "/v1.41/containers/shop-web-v1/json" {
		t.Fatalf("path = %q", p)
	}
}

func TestInspectNoHealthAndNotFound(t *testing.T) {
	code := 200
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		if code == 404 {
			reply(w, 404, `{"message":"No such container: x"}`)
			return
		}
		reply(w, 200, `{"Id":"i","Name":"/n","Created":"2026-12-01T10:20:30Z","State":{"Status":"exited"},"Config":{}}`)
	})
	got, err := c.Inspect(context.Background(), "n")
	if err != nil || got.Health != "" || got.State != "exited" {
		t.Fatalf("%+v %v", got, err)
	}
	code = 404
	if _, err := c.Inspect(context.Background(), "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestListFiltersByLabel(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `[{"Id":"a1","Names":["/shop-web-v1"],"Image":"ghcr.io/bigint/shop:v1","ImageID":"sha256:b0c1","Created":1764584430,"State":"running","Status":"Up 2 minutes (healthy)","Labels":{"service":"shop","role":"web"}}]`)
	})
	got, err := c.List(context.Background(), map[string]string{"role": "web", "service": "shop"}, true)
	if err != nil {
		t.Fatal(err)
	}
	g := f.last()
	if g.Method != "GET" || g.Path != "/v1.41/containers/json" {
		t.Fatalf("%+v", g)
	}
	q, _ := parseQuery(g.RawQuery)
	if q["filters"] != `{"label":["role=web","service=shop"]}` || q["all"] != "1" {
		t.Fatalf("query = %v", q)
	}
	if len(got) != 1 || got[0].Health != "healthy" || got[0].Name != "shop-web-v1" || got[0].State != "running" || got[0].ImageID != "sha256:b0c1" ||
		got[0].Created.Unix() != 1764584430 || got[0].Labels["service"] != "shop" {
		t.Fatalf("got = %+v", got)
	}
}

func TestListNoFiltersNotAll(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) { reply(w, 200, `[]`) })
	got, err := c.List(context.Background(), nil, false)
	if err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
	if q := f.last().RawQuery; strings.Contains(q, "all") || strings.Contains(q, "filters") {
		t.Fatalf("query = %q", q)
	}
}

func parseQuery(raw string) (map[string]string, error) {
	vals, err := url.ParseQuery(raw)
	m := map[string]string{}
	for k, v := range vals {
		m[k] = v[0]
	}
	return m, err
}

func frame(stream byte, s string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return append(h, s...)
}

func TestExecReturnsExitCode(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/containers/app/exec"):
			reply(w, 201, `{"Id":"exec1"}`)
		case strings.HasSuffix(r.URL.Path, "/exec/exec1/start"):
			w.Header().Set("Content-Type", "application/vnd.docker.raw-stream")
			w.WriteHeader(200)
			w.Write(frame(1, "hello "))
			w.Write(frame(2, "oops\n"))
			w.Write(frame(1, "bye"))
		case strings.HasSuffix(r.URL.Path, "/exec/exec1/json"):
			reply(w, 200, `{"ID":"exec1","Running":false,"ExitCode":3}`)
		default:
			reply(w, 500, `{"message":"unexpected"}`)
		}
	})
	code, out, err := c.Exec(context.Background(), "app", []string{"sh", "-c", "exit 3"})
	if err != nil {
		t.Fatal(err)
	}
	if code != 3 || out != "hello oops\nbye" {
		t.Fatalf("code=%d out=%q", code, out)
	}
	reqs := f.all()
	if len(reqs) != 3 {
		t.Fatalf("%d requests", len(reqs))
	}
	var cb struct {
		AttachStdout, AttachStderr bool
		Cmd                        []string
	}
	json.Unmarshal(reqs[0].Body, &cb)
	if !cb.AttachStdout || !cb.AttachStderr || len(cb.Cmd) != 3 {
		t.Fatalf("create body = %s", reqs[0].Body)
	}
	var sb struct{ Detach, Tty bool }
	json.Unmarshal(reqs[1].Body, &sb)
	if sb.Detach || sb.Tty {
		t.Fatalf("start body = %s", reqs[1].Body)
	}
}

func TestExecCapsOutput(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/exec"):
			reply(w, 201, `{"Id":"e"}`)
		case strings.HasSuffix(r.URL.Path, "/start"):
			chunk := strings.Repeat("x", 512<<10)
			for i := 0; i < 4; i++ {
				w.Write(frame(1, chunk))
			}
		default:
			reply(w, 200, `{"ExitCode":0}`)
		}
	})
	_, out, err := c.Exec(context.Background(), "app", []string{"true"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1<<20 {
		t.Fatalf("len = %d", len(out))
	}
}

func TestExecContainerMissing(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 404, `{"message":"No such container: app"}`)
	})
	if _, _, err := c.Exec(context.Background(), "app", []string{"true"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestListHealthFromStatus(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `[
 {"Id":"a","Names":["/a"],"State":"running","Status":"Up 5 seconds (unhealthy)"},
 {"Id":"b","Names":["/b"],"State":"running","Status":"Up 1 second (health: starting)"},
 {"Id":"c","Names":["/c"],"State":"running","Status":"Up 3 hours"},
 {"Id":"d","Names":["/d"],"State":"exited","Status":"Exited (0) 2 minutes ago"}]`)
	})
	got, err := c.List(context.Background(), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"unhealthy", "starting", "", ""}
	for i, w := range want {
		if got[i].Health != w {
			t.Errorf("%s: health = %q, want %q", got[i].Name, got[i].Health, w)
		}
	}
}

func TestStopOutlivesHeaderTimeout(t *testing.T) {
	c, f := newClientTimeout(t, 100*time.Millisecond, func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/stop") {
			time.Sleep(400 * time.Millisecond)
		}
		reply(w, 204, "")
	})
	if err := c.Stop(context.Background(), "abc", 5*time.Second); err != nil {
		t.Fatalf("stop: %v", err)
	}
	// One-shot calls are still bound by the header timeout.
	c2, _ := newClientTimeout(t, 100*time.Millisecond, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(400 * time.Millisecond)
		reply(w, 204, "")
	})
	if err := c2.Start(context.Background(), "abc"); err == nil {
		t.Fatal("start should hit the header timeout")
	}
	_ = f
}

func TestStopClampsTimeout(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) { reply(w, 204, "") })
	for _, tc := range []struct {
		d    time.Duration
		want string
	}{{500 * time.Millisecond, "t=1"}, {-3 * time.Second, "t=0"}, {0, "t=0"}, {1500 * time.Millisecond, "t=2"}} {
		if err := c.Stop(context.Background(), "abc", tc.d); err != nil {
			t.Fatal(err)
		}
		if q := f.last().RawQuery; q != tc.want {
			t.Errorf("Stop(%v) query = %q, want %q", tc.d, q, tc.want)
		}
	}
}

func TestNegotiate(t *testing.T) {
	for server, want := range map[string]string{
		"":     "1.41", // daemon does not say
		"1.40": "1.41", // too old: it refuses 1.41 with a clear message
		"1.41": "1.41", // Engine 20.10
		"1.43": "1.43", // Engine 24
		"1.47": "1.47", // Engine 27
		"1.52": "1.47", // Engine 29, which refuses anything below 1.44
		"2.0":  "1.47",
	} {
		if got := negotiate(server); got != want {
			t.Errorf("negotiate(%q) = %q, want %q", server, got, want)
		}
	}
}

func TestVersionAskedOnceAndUsed(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) { reply(w, 200, `[]`) })
	f.daemon = "1.52"
	for range 3 {
		if _, err := c.List(context.Background(), nil, false); err != nil {
			t.Fatal(err)
		}
	}
	if f.pings != 1 {
		t.Fatalf("asked the version %d times", f.pings)
	}
	if p := f.last().Path; p != "/v1.47/containers/json" {
		t.Fatalf("path = %q", p)
	}
}

func TestVersionAskFailureIsRetried(t *testing.T) {
	var fail atomic.Bool
	fail.Store(true)
	dir, err := os.MkdirTemp("", "d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/_ping" {
			if fail.Load() {
				w.WriteHeader(500)
				return
			}
			w.Header().Set("Api-Version", "1.45")
			return
		}
		if r.URL.Path != "/v1.45/_ping" {
			w.WriteHeader(400)
		}
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	c := New(func(ctx context.Context) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", sock)
	})
	if err := c.Ping(context.Background()); err == nil {
		t.Fatal("want error when the daemon fails the version ask")
	}
	fail.Store(false)
	if err := c.Ping(context.Background()); err != nil {
		t.Fatalf("second try: %v", err)
	}
}

func TestBuildStreamsLogAndFailsOnErrorLine(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `{"stream":"Step 1/2"}`+"\n"+`{"error":"boom","errorDetail":{"message":"boom"}}`+"\n")
	})
	var log bytes.Buffer
	err := c.Build(context.Background(), "reg/app:v1", strings.NewReader("TARBYTES"), &log)
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(log.String(), "Step 1/2") {
		t.Fatalf("log = %q", log.String())
	}
	got := f.last()
	if got.Method != "POST" || got.Path != "/v1.41/build" {
		t.Fatalf("request = %+v", got)
	}
	q, _ := url.ParseQuery(got.RawQuery)
	if q.Get("t") != "reg/app:v1" || q.Get("rm") != "1" || q.Get("forcerm") != "1" {
		t.Fatalf("query = %q", got.RawQuery)
	}
	if ct := got.Header.Get("Content-Type"); ct != "application/x-tar" {
		t.Fatalf("content-type = %q", ct)
	}
	if string(got.Body) != "TARBYTES" {
		t.Fatalf("body = %q", got.Body)
	}
}

func TestBuildSuccess(t *testing.T) {
	c, _ := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `{"stream":"Successfully built abc"}`+"\n")
	})
	var log bytes.Buffer
	if err := c.Build(context.Background(), "app:1", strings.NewReader("x"), &log); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(log.String(), "Successfully built abc") {
		t.Fatalf("log = %q", log.String())
	}
}

func TestPushSendsRegistryAuth(t *testing.T) {
	c, f := newClient(t, func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, `{"status":"The push refers to repository"}`+"\n"+`{"error":"denied","errorDetail":{"message":"denied"}}`+"\n")
	})
	var log bytes.Buffer
	err := c.Push(context.Background(), "localhost:5000/bigint/app:v1", &RegistryAuth{Server: "localhost:5000", Username: "u", Password: "s3cret"}, &log)
	if err == nil || !strings.Contains(err.Error(), "denied") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(log.String(), "s3cret") || strings.Contains(err.Error(), "s3cret") {
		t.Fatal("password leaked")
	}
	got := f.last()
	if got.Method != "POST" || got.Path != "/v1.41/images/localhost:5000/bigint/app/push" {
		t.Fatalf("request = %+v", got)
	}
	if got.RawQuery != "tag=v1" {
		t.Fatalf("query = %q", got.RawQuery)
	}
	raw, err := base64.URLEncoding.DecodeString(padB64(got.Header.Get("X-Registry-Auth")))
	if err != nil {
		t.Fatal(err)
	}
	var a map[string]string
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	if a["username"] != "u" || a["password"] != "s3cret" || a["serveraddress"] != "localhost:5000" {
		t.Fatalf("auth = %v", a)
	}
}
