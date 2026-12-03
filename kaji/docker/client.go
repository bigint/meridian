// Package docker is a small typed client for the Docker Engine API. It
// speaks HTTP over whatever connection dial returns (in Kaji, an SSH channel
// to /var/run/docker.sock), and uses no Docker SDK.
package docker

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// The client speaks API versions minAPI to maxAPI: every endpoint and
	// field it uses exists from minAPI (Engine 20.10) on. It asks the daemon
	// for its version once and uses the highest both support, because
	// daemons refuse a version above their own and Engine 29 on refuses any
	// below 1.44.
	minAPI = "1.41"
	maxAPI = "1.47"

	callTimeout   = 30 * time.Second
	maxResponse   = 16 << 20
	maxExecOutput = 1 << 20
)

// Client talks to one Docker Engine.
type Client struct {
	// http is for one-shot calls; each is additionally bounded by callTimeout.
	http *http.Client
	// stream has no overall timeout (a pull or exec runs as long as it runs,
	// bounded by ctx); only the time to the response headers is limited.
	stream *http.Client

	mu      sync.Mutex
	version string // negotiated API version, e.g. "1.43"; empty until asked
}

// New returns a Client that reaches Docker through connections from dial.
func New(dial func(ctx context.Context) (net.Conn, error)) *Client {
	return newWithHeaderTimeout(dial, callTimeout)
}

// newWithHeaderTimeout is New with the one-shot header timeout injectable for tests.
func newWithHeaderTimeout(dial func(ctx context.Context) (net.Conn, error), headerTimeout time.Duration) *Client {
	dc := func(ctx context.Context, _, _ string) (net.Conn, error) { return dial(ctx) }
	// Streams (pull, exec, stop) get a transport with no header timeout: Docker
	// answers a stop only once the container has exited, and a pull or exec
	// when it is done. Their bound is ctx.
	return &Client{
		http:   &http.Client{Transport: &http.Transport{DialContext: dc, ResponseHeaderTimeout: headerTimeout}},
		stream: &http.Client{Transport: &http.Transport{DialContext: dc}},
	}
}

// Close drops idle connections.
func (c *Client) Close() {
	c.http.CloseIdleConnections()
	c.stream.CloseIdleConnections()
}

// apiError is a non-2xx answer.
type apiError struct {
	method, path string
	status       int
	message      string
}

func (e *apiError) Error() string {
	return fmt.Sprintf("%s %s: %d %s", e.method, e.path, e.status, e.message)
}

func statusOf(err error) int {
	var ae *apiError
	if errors.As(err, &ae) {
		return ae.status
	}
	return 0
}

// apiVersion returns the API version to use, asking the daemon on first use.
// A failed ask is not remembered, so the next call asks again.
func (c *Client) apiVersion(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.version != "" {
		return c.version, nil
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	// The unversioned ping is answered by every daemon, with its API version
	// in a header.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/_ping", nil)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("GET /_ping: %w", err)
	}
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return "", &apiError{http.MethodGet, "/_ping", resp.StatusCode, http.StatusText(resp.StatusCode)}
	}
	c.version = negotiate(resp.Header.Get("Api-Version"))
	return c.version, nil
}

// negotiate picks the version to speak to a daemon reporting server: the
// highest both support. A daemon older than minAPI (or one that does not say)
// gets minAPI and refuses it with a message naming both versions.
func negotiate(server string) string {
	switch {
	case server == "" || versionLess(server, minAPI):
		return minAPI
	case versionLess(maxAPI, server):
		return maxAPI
	}
	return server
}

// versionLess compares "major.minor" versions; malformed parts count as 0.
func versionLess(a, b string) bool {
	parse := func(v string) (int, int) {
		major, minor, _ := strings.Cut(v, ".")
		x, _ := strconv.Atoi(major)
		y, _ := strconv.Atoi(minor)
		return x, y
	}
	am, an := parse(a)
	bm, bn := parse(b)
	return am < bm || (am == bm && an < bn)
}

// open sends the request and returns the response for any 2xx or 304 status.
// Other statuses become an *apiError carrying Docker's message.
func (c *Client) open(ctx context.Context, hc *http.Client, method, path string, q url.Values, body any, hdr http.Header) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, fmt.Errorf("%s %s: %w", method, path, err)
		}
		rd = bytes.NewReader(b)
		hdr = hdr.Clone()
		if hdr == nil {
			hdr = http.Header{}
		}
		hdr.Set("Content-Type", "application/json")
	}
	return c.openRaw(ctx, hc, method, path, q, rd, hdr)
}

// openRaw is open with a ready request body, sent with the headers in hdr.
func (c *Client) openRaw(ctx context.Context, hc *http.Client, method, path string, q url.Values, rd io.Reader, hdr http.Header) (*http.Response, error) {
	version, err := c.apiVersion(ctx)
	if err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "http", Host: "docker", Path: "/v" + version + path, RawQuery: q.Encode()}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), rd)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	if resp.StatusCode/100 == 2 || resp.StatusCode == http.StatusNotModified {
		return resp, nil
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	msg := strings.TrimSpace(string(raw))
	var m struct{ Message string }
	if json.Unmarshal(raw, &m) == nil && m.Message != "" {
		msg = m.Message
	}
	if msg == "" {
		msg = http.StatusText(resp.StatusCode)
	}
	return nil, &apiError{method, path, resp.StatusCode, msg}
}

// call performs a one-shot request bounded by callTimeout and returns the
// (size-limited) body.
func (c *Client) call(ctx context.Context, method, path string, q url.Values, body any) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	resp, err := c.open(ctx, c.http, method, path, q, body, nil)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return nil, 0, fmt.Errorf("%s %s: read: %w", method, path, err)
	}
	return b, resp.StatusCode, nil
}

// callJSON is call plus decoding the answer into v.
func (c *Client) callJSON(ctx context.Context, method, path string, q url.Values, body, v any) error {
	b, _, err := c.call(ctx, method, path, q, body)
	if err != nil {
		return err
	}
	if v == nil {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s %s: decode: %w", method, path, err)
	}
	return nil
}

func notFound(method, path string, err error) error {
	if statusOf(err) == http.StatusNotFound {
		return fmt.Errorf("%s %s: %w", method, path, ErrNotFound)
	}
	return err
}

// Ping checks that Docker answers.
func (c *Client) Ping(ctx context.Context) error {
	_, _, err := c.call(ctx, http.MethodGet, "/_ping", nil, nil)
	return err
}

// EnsureNetwork creates the bridge network name unless it exists. With a
// subnet, the network is made on it, and an existing network on another
// subnet is an error that names both: Docker can't move a network.
func (c *Client) EnsureNetwork(ctx context.Context, name, subnet string) error {
	var existing struct {
		IPAM struct{ Config []struct{ Subnet string } }
	}
	err := c.callJSON(ctx, http.MethodGet, "/networks/"+name, nil, nil, &existing)
	if err == nil {
		if subnet == "" {
			return nil
		}
		var have []string
		for _, cfg := range existing.IPAM.Config {
			if cfg.Subnet == subnet {
				return nil
			}
			have = append(have, cfg.Subnet)
		}
		return fmt.Errorf("network %s is on %s, not %s: remove it, with its containers, to move it", name, strings.Join(have, ", "), subnet)
	}
	if statusOf(err) != http.StatusNotFound {
		return err
	}
	body := map[string]any{"Name": name, "Driver": "bridge", "CheckDuplicate": true}
	if subnet != "" {
		body["IPAM"] = map[string]any{"Config": []map[string]string{{"Subnet": subnet}}}
	}
	err = c.callJSON(ctx, http.MethodPost, "/networks/create", nil, body, nil)
	if statusOf(err) == http.StatusConflict {
		return nil // created concurrently
	}
	return err
}

// encodeAuth encodes a registry credential for the X-Registry-Auth header.
func encodeAuth(a *RegistryAuth) (http.Header, error) {
	if a == nil {
		return nil, nil
	}
	b, err := json.Marshal(map[string]string{
		"username": a.Username, "password": a.Password, "serveraddress": a.Server,
	})
	if err != nil {
		return nil, err
	}
	return http.Header{"X-Registry-Auth": {base64.URLEncoding.EncodeToString(b)}}, nil
}

// Pull pulls ref, reading the progress stream to its end. An error message in
// the stream is returned as an error.
func (c *Client) Pull(ctx context.Context, ref string, a *RegistryAuth) error {
	repo, tag := splitRef(ref)
	q := url.Values{"fromImage": {repo}, "tag": {tag}}
	hdr, err := encodeAuth(a)
	if err != nil {
		return err
	}
	resp, err := c.open(ctx, c.stream, http.MethodPost, "/images/create", q, nil, hdr)
	if err != nil {
		return fmt.Errorf("pull %s: %w", ref, err)
	}
	defer resp.Body.Close()
	return readProgress(resp.Body, "pull "+ref, "/images/create", nil)
}

// Build builds an image tagged tag from the tar archive in buildContext
// (which holds the Dockerfile). Build output goes to log; an error line in
// the stream is returned as an error.
func (c *Client) Build(ctx context.Context, tag string, buildContext io.Reader, log io.Writer) error {
	q := url.Values{"t": {tag}, "rm": {"1"}, "forcerm": {"1"}}
	hdr := http.Header{"Content-Type": {"application/x-tar"}}
	resp, err := c.openRaw(ctx, c.stream, http.MethodPost, "/build", q, buildContext, hdr)
	if err != nil {
		return fmt.Errorf("build %s: %w", tag, err)
	}
	defer resp.Body.Close()
	return readProgress(resp.Body, "build "+tag, "/build", log)
}

// Push pushes ref to its registry, authenticating with a when it is not nil.
// Progress goes to log; an error line in the stream is returned as an error.
func (c *Client) Push(ctx context.Context, ref string, a *RegistryAuth, log io.Writer) error {
	repo, tag := splitRef(ref)
	hdr, err := encodeAuth(a)
	if err != nil {
		return err
	}
	resp, err := c.open(ctx, c.stream, http.MethodPost, "/images/"+repo+"/push", url.Values{"tag": {tag}}, nil, hdr)
	if err != nil {
		return fmt.Errorf("push %s: %w", ref, err)
	}
	defer resp.Body.Close()
	return readProgress(resp.Body, "push "+ref, "/images/"+repo+"/push", log)
}

// readProgress reads Docker's JSON progress stream to its end, copying
// stream and plain status lines to log (which may be nil). It returns the
// first error message in the stream, prefixed with what.
func readProgress(r io.Reader, what, path string, log io.Writer) error {
	dec := json.NewDecoder(r)
	var first error
	for {
		var m struct {
			Stream      string
			Status      string
			ID          string `json:"id"`
			Error       string
			ErrorDetail struct{ Message string }
		}
		if err := dec.Decode(&m); err != nil {
			if err == io.EOF {
				return first
			}
			if first != nil {
				return first
			}
			return fmt.Errorf("POST %s: read progress: %w", path, err)
		}
		if log != nil {
			switch {
			case m.Stream != "":
				io.WriteString(log, m.Stream)
			case m.Status != "" && m.ID == "":
				io.WriteString(log, m.Status+"\n")
			}
		}
		if first == nil {
			switch {
			case m.ErrorDetail.Message != "":
				first = fmt.Errorf("%s: %s", what, m.ErrorDetail.Message)
			case m.Error != "":
				first = fmt.Errorf("%s: %s", what, m.Error)
			}
		}
	}
}

// splitRef splits "host:5000/repo/name:tag" at the last ':' after the last
// '/'. A missing tag is "latest". A digest reference is returned as the tag.
func splitRef(ref string) (repo, tag string) {
	if i := strings.Index(ref, "@"); i >= 0 {
		return ref[:i], ref[i+1:]
	}
	slash := strings.LastIndex(ref, "/")
	if colon := strings.LastIndex(ref, ":"); colon > slash {
		return ref[:colon], ref[colon+1:]
	}
	return ref, "latest"
}

// ImageID returns the ID of the local image ref.
func (c *Client) ImageID(ctx context.Context, ref string) (string, error) {
	path := "/images/" + ref + "/json"
	var out struct {
		ID string `json:"Id"`
	}
	if err := c.callJSON(ctx, http.MethodGet, path, nil, nil, &out); err != nil {
		return "", notFound(http.MethodGet, path, err)
	}
	return out.ID, nil
}

type portBinding struct {
	HostIP   string `json:"HostIp"`
	HostPort string
}

// parsePort reads "[host_ip:]host_port:container_port[/proto]".
func parsePort(s string) (key string, b portBinding, err error) {
	spec, proto := s, "tcp"
	if i := strings.LastIndex(s, "/"); i >= 0 {
		spec, proto = s[:i], s[i+1:]
	}
	if proto != "tcp" && proto != "udp" {
		return "", b, fmt.Errorf("port %q: protocol must be tcp or udp", s)
	}
	parts := strings.Split(spec, ":")
	switch len(parts) {
	case 2:
	case 3:
		if net.ParseIP(parts[0]) == nil {
			return "", b, fmt.Errorf("port %q: bad host ip %q", s, parts[0])
		}
		b.HostIP, parts = parts[0], parts[1:]
	default:
		return "", b, fmt.Errorf("port %q: want [host_ip:]host_port:container_port", s)
	}
	for _, p := range parts {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", b, fmt.Errorf("port %q: bad port %q", s, p)
		}
	}
	b.HostPort = parts[0]
	return parts[1] + "/" + proto, b, nil
}

// restartPolicy turns docker run's --restart form ("no", "always",
// "on-failure:10") into the Engine API's RestartPolicy; "" is unless-stopped.
func restartPolicy(s string) (map[string]any, error) {
	if s == "" {
		s = "unless-stopped"
	}
	name, count, ok := strings.Cut(s, ":")
	if !ok {
		return map[string]any{"Name": name}, nil
	}
	n, err := strconv.Atoi(count)
	if err != nil || n < 0 || name != "on-failure" {
		return nil, fmt.Errorf("restart policy %q: want on-failure:<retries>", s)
	}
	return map[string]any{"Name": name, "MaximumRetryCount": n}, nil
}

// Create creates a container named name and returns its ID. Every container
// gets json-file logs rotated at 10 MB, keeping three files.
func (c *Client) Create(ctx context.Context, name string, s ContainerSpec) (string, error) {
	exposed := map[string]struct{}{}
	bindings := map[string][]portBinding{}
	for _, p := range s.Ports {
		key, b, err := parsePort(p)
		if err != nil {
			return "", err
		}
		exposed[key] = struct{}{}
		bindings[key] = append(bindings[key], b)
	}
	restart, err := restartPolicy(s.Restart)
	if err != nil {
		return "", err
	}
	host := map[string]any{
		"Binds":         s.Volumes,
		"PortBindings":  bindings,
		"RestartPolicy": restart,
		// Rotate logs: Docker's default json-file driver keeps them forever.
		"LogConfig": map[string]any{
			"Type":   "json-file",
			"Config": map[string]string{"max-size": "10m", "max-file": "3"},
		},
	}
	body := map[string]any{
		"Image":        s.Image,
		"Cmd":          s.Cmd,
		"Env":          s.Env,
		"Labels":       s.Labels,
		"ExposedPorts": exposed,
		"HostConfig":   host,
	}
	if s.Network != "" {
		host["NetworkMode"] = s.Network
		body["NetworkingConfig"] = map[string]any{
			"EndpointsConfig": map[string]any{s.Network: map[string]any{}},
		}
	}
	var out struct {
		ID string `json:"Id"`
	}
	err = c.callJSON(ctx, http.MethodPost, "/containers/create", url.Values{"name": {name}}, body, &out)
	if statusOf(err) == http.StatusConflict {
		return "", fmt.Errorf("create %s: %w: %v", name, ErrNameTaken, err)
	}
	if err != nil {
		return "", err
	}
	return out.ID, nil
}

// Start starts a container; one already running is fine.
func (c *Client) Start(ctx context.Context, id string) error {
	path := "/containers/" + id + "/start"
	_, _, err := c.call(ctx, http.MethodPost, path, nil, nil)
	return notFound(http.MethodPost, path, err)
}

// Stop stops a container, waiting timeout before Docker kills it. One that is
// already stopped is fine.
func (c *Client) Stop(ctx context.Context, id string, timeout time.Duration) error {
	path := "/containers/" + id + "/stop"
	// Whole seconds: a positive sub-second timeout rounds up, a negative one is 0.
	secs := int((timeout + time.Second - 1) / time.Second)
	if secs < 0 {
		secs = 0
	}
	q := url.Values{"t": {strconv.Itoa(secs)}}
	// Docker answers only after the container exits or is killed, up to the
	// stop timeout, so bound the call by ctx alone, with room to spare.
	ctx, cancel := context.WithTimeout(ctx, time.Duration(secs)*time.Second+callTimeout)
	defer cancel()
	resp, err := c.open(ctx, c.stream, http.MethodPost, path, q, nil, nil)
	if err != nil {
		return notFound(http.MethodPost, path, err)
	}
	resp.Body.Close()
	return nil
}

// Remove force-removes a container, keeping its volumes. A missing container
// is fine.
func (c *Client) Remove(ctx context.Context, id string) error {
	_, _, err := c.call(ctx, http.MethodDelete, "/containers/"+id, url.Values{"force": {"1"}}, nil)
	if statusOf(err) == http.StatusNotFound {
		return nil
	}
	return err
}

// Rename renames a container.
func (c *Client) Rename(ctx context.Context, id, name string) error {
	path := "/containers/" + id + "/rename"
	_, _, err := c.call(ctx, http.MethodPost, path, url.Values{"name": {name}}, nil)
	switch statusOf(err) {
	case http.StatusConflict:
		return fmt.Errorf("rename to %s: %w: %v", name, ErrNameTaken, err)
	case http.StatusNotFound:
		return notFound(http.MethodPost, path, err)
	}
	return err
}

// Inspect returns one container by ID or name.
func (c *Client) Inspect(ctx context.Context, idOrName string) (Container, error) {
	path := "/containers/" + idOrName + "/json"
	var in struct {
		ID      string `json:"Id"`
		Name    string
		Image   string
		Created string
		State   struct {
			Status string
			Health *struct{ Status string }
		}
		Config struct {
			Image  string
			Labels map[string]string
		}
		HostConfig      struct{ AutoRemove bool }
		NetworkSettings struct {
			Networks map[string]struct{ IPAddress string }
		}
	}
	if err := c.callJSON(ctx, http.MethodGet, path, nil, nil, &in); err != nil {
		return Container{}, notFound(http.MethodGet, path, err)
	}
	out := Container{
		ID:      in.ID,
		Name:    strings.TrimPrefix(in.Name, "/"),
		Image:   in.Config.Image,
		ImageID: in.Image,
		State:   in.State.Status,
		Labels:  in.Config.Labels,
		// install.sh's systemd units run their containers with --rm.
		AutoRemove: in.HostConfig.AutoRemove,
		Addresses:  map[string]string{},
	}
	for name, n := range in.NetworkSettings.Networks {
		if n.IPAddress != "" {
			out.Addresses[name] = n.IPAddress
		}
	}
	if in.State.Health != nil {
		out.Health = in.State.Health.Status
	}
	if t, err := time.Parse(time.RFC3339Nano, in.Created); err == nil {
		out.Created = t
	}
	return out, nil
}

// List returns the containers carrying all of labels; all includes stopped ones.
func (c *Client) List(ctx context.Context, labels map[string]string, all bool) ([]Container, error) {
	q := url.Values{}
	if all {
		q.Set("all", "1")
	}
	if len(labels) > 0 {
		l := make([]string, 0, len(labels))
		for k, v := range labels {
			l = append(l, k+"="+v)
		}
		sort.Strings(l)
		f, _ := json.Marshal(map[string][]string{"label": l})
		q.Set("filters", string(f))
	}
	var in []struct {
		ID      string `json:"Id"`
		Names   []string
		Image   string
		ImageID string
		Created int64
		State   string
		Status  string
		Labels  map[string]string
	}
	if err := c.callJSON(ctx, http.MethodGet, "/containers/json", q, nil, &in); err != nil {
		return nil, err
	}
	out := make([]Container, 0, len(in))
	for _, e := range in {
		ct := Container{ID: e.ID, Image: e.Image, ImageID: e.ImageID, State: e.State,
			Health: healthFromStatus(e.Status), Labels: e.Labels, Created: time.Unix(e.Created, 0)}
		if len(e.Names) > 0 {
			ct.Name = strings.TrimPrefix(e.Names[0], "/")
		}
		out = append(out, ct)
	}
	return out, nil
}

// Exec runs cmd in a running container and returns its exit code and combined
// stdout and stderr (capped at 1 MiB).
func (c *Client) Exec(ctx context.Context, container string, cmd []string) (int, string, error) {
	createPath := "/containers/" + container + "/exec"
	var created struct {
		ID string `json:"Id"`
	}
	err := c.callJSON(ctx, http.MethodPost, createPath, nil,
		map[string]any{"AttachStdout": true, "AttachStderr": true, "Cmd": cmd}, &created)
	if err != nil {
		return 0, "", notFound(http.MethodPost, createPath, err)
	}
	startPath := "/exec/" + created.ID + "/start"
	resp, err := c.open(ctx, c.stream, http.MethodPost, startPath, nil,
		map[string]any{"Detach": false, "Tty": false}, nil)
	if err != nil {
		return 0, "", err
	}
	out, err := readMultiplexed(resp.Body, maxExecOutput)
	resp.Body.Close()
	if err != nil {
		return 0, "", fmt.Errorf("POST %s: %w", startPath, err)
	}
	var st struct{ ExitCode int }
	if err := c.callJSON(ctx, http.MethodGet, "/exec/"+created.ID+"/json", nil, nil, &st); err != nil {
		return 0, "", err
	}
	return st.ExitCode, out, nil
}

// readMultiplexed reads Docker's stream framing (8-byte header: stream type,
// three zero bytes, big-endian length), joining stdout and stderr and keeping
// at most limit bytes. The rest is read and dropped so the process isn't
// blocked on a full pipe.
func readMultiplexed(r io.Reader, limit int) (string, error) {
	var buf bytes.Buffer
	var hdr [8]byte
	for {
		if _, err := io.ReadFull(r, hdr[:]); err != nil {
			if err == io.EOF {
				return buf.String(), nil
			}
			return "", fmt.Errorf("read stream header: %w", err)
		}
		n := int64(binary.BigEndian.Uint32(hdr[4:]))
		keep := int64(limit - buf.Len())
		if keep > n {
			keep = n
		}
		if keep > 0 {
			if _, err := io.CopyN(&buf, r, keep); err != nil {
				return "", fmt.Errorf("read stream: %w", err)
			}
			n -= keep
		}
		if _, err := io.CopyN(io.Discard, r, n); err != nil {
			return "", fmt.Errorf("read stream: %w", err)
		}
	}
}

// healthFromStatus reads the health check state from a list entry's Status
// ("Up 2 minutes (healthy)"), which has no structured Health field.
func healthFromStatus(status string) string {
	switch {
	case strings.HasSuffix(status, "(healthy)"):
		return "healthy"
	case strings.HasSuffix(status, "(unhealthy)"):
		return "unhealthy"
	case strings.HasSuffix(status, "(health: starting)"):
		return "starting"
	}
	return ""
}
