# Kaji and Torii Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Build Kaji, a Go CLI that deploys an app described in Meridian's own config format to servers over SSH, and Torii, a Go proxy on each server that routes, terminates TLS and switches versions with zero downtime.

**Architecture:** Two new Go modules. `kaji/` holds the config package (`appconfig`, exported for the server's later use), a small Docker Engine API client that runs over an SSH-forwarded unix socket, a pure deploy planner and the runner that executes it. `torii/` holds a routing table with atomic swaps, a reverse proxy with per-target drain, a health checker, a unix-socket control API with its CLI, autocert TLS and JSON state. Kaji drives Torii with `docker exec torii torii deploy …`.

**Tech Stack:** Go 1.27, `golang.org/x/crypto/ssh`, `golang.org/x/crypto/ssh/agent`, `golang.org/x/crypto/ssh/knownhosts`, `golang.org/x/crypto/acme/autocert`, `go.yaml.in/yaml/v3`, the standard library. No Docker SDK.

**Spec:** `contributing/specs/2026-12-02-kaji-torii-design.md`

## Global Constraints

- Module paths: `github.com/bigint/meridian/kaji`, `github.com/bigint/meridian/torii`; `go 1.27` in both `go.mod`.
- App container name: `<app>-<role>[-<destination>]-<version>`; labels `service=<app>`, `role=<role>`, `destination=<destination>` (empty string when none), `meridian.version=<version>`.
- Accessory container name and its only identity label: `<app>-<accessory>`, label `service=<app>-<accessory>`.
- Docker network: `meridian`. Proxy container: `torii`. Torii image: `ghcr.io/bigint/meridian-torii:<kaji version>`.
- Torii control socket: `/run/torii/torii.sock`; state file: `/var/lib/torii/state.json`; cert cache: `/var/lib/torii/certs`; Kaji mounts the volume `torii_state:/var/lib/torii` and the volume `torii_run:/run/torii`.
- Defaults: `health_path` `/up`, `health_timeout` `30s`, drain timeout `30s`, health interval `1s`, non-HTTP settle time `5s`, stopped versions kept `5`, `--parallel` `10`, SSH user `root`, SSH port `22`.
- Name rule for app, role, destination, accessory: `^[a-z0-9][a-z0-9-]*$`, at most 40 characters. Version rule: `^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`.
- Request log line: one JSON object per request on stdout with `time`, `level` (`"INFO"`), `msg` (`"Request"`), `service`, `target`, `host`, `path`, `query`, `method`, `status`, `duration` (nanoseconds, integer), `remote_addr`, `req_content_length`, `resp_content_length`, `user_agent`, `proto`, `scheme`, and `req_<lowercased_header_with_underscores>` for each logged header (e.g. `req_cf_connecting_ip`).
- Kamal is not named in any new identifier, message or doc, except in `kaji import`, which converts from it.
- Each module passes `gofmt -l .` (empty), `go vet ./...`, `staticcheck ./...` and `go test -race ./...`; existing suites stay green.

## Review Focus

1. **A deploy that fails health must leave the old version serving.** Expect: new container stopped and removed, Torii still routes to the old target, lock released, exit non-zero. Test: Task 10 `TestRunHealthFailureKeepsOld`.
2. **Requests in flight during a switch.** Expect: none dropped; the old target finishes them before it stops. Test: Task 4 `TestDeployDrainsInFlight`.
3. **Redeploying the same version** (a CI rerun). Expect: running container with the same name and image is kept, not renamed and recreated; command succeeds. Test: Task 9 `TestPlanSameVersionKeeps`.
4. **A stale or concurrent lock.** Expect: the second deploy fails fast naming the holder and when it took the lock; `kaji lock release` frees it. Test: Task 10 `TestRunLockHeld`.
5. **Torii restarts.** Expect: routes come back from `state.json`, no deploy needed; a half-written state file never results (atomic rename). Test: Task 5 `TestStateSurvivesRestart`.

---

### Task 1: `appconfig`: load a base file

**Files:**
- Create: `kaji/go.mod`, `kaji/appconfig/config.go`, `kaji/appconfig/load.go`, `kaji/appconfig/error.go`
- Test: `kaji/appconfig/load_test.go`, `kaji/appconfig/testdata/shop.yml`

**Interfaces:**
- Produces:
  - `type Config struct { App, Image, Destination string; Roles []Role; Env Env; Registry Registry; SSH SSH; Volumes []string; Labels map[string]string; Accessories []Accessory }`
  - `type Role struct { Name string; Hosts []string; Port int; Cmd []string; HTTP *HTTP; Env Env }`
  - `type HTTP struct { Hosts []string; TLS bool; HealthPath string; HealthTimeout time.Duration; LogRequestHeaders []string }`
  - `type Env struct { Clear map[string]string; Secret []string }`
  - `type Registry struct { Server, Username, Password string }` (Password is a secret's name)
  - `type SSH struct { User string; Port int; KnownHosts string }`
  - `type Accessory struct { Name, Image string; Hosts, Ports, Cmd []string; Env Env; Volumes []string }`
  - `type Error struct { File string; Line int; Message string }` with `Error() string` formatted `"<file>:<line>: <message>"` (`"<file>: <message>"` when Line is 0)
  - `func Load(files map[string]string, path, destination string) (*Config, error)`; files maps repo-relative paths to contents, so the server can call it on files fetched from GitHub

- [ ] **Step 1: Write the failing tests**

`TestLoadBase`: load `testdata/shop.yml` (the spec's example, minus the destination overlay) with destination `""`; assert `App == "shop"`, `Roles` in file order `["web","jobs"]`, `Roles[0].HTTP.HealthPath == "/up"`, `Roles[0].HTTP.HealthTimeout == 30*time.Second`, `Roles[1].HTTP == nil`, `SSH == SSH{User: "root", Port: 22}`, `Accessories[0].Name == "db"`.
`TestLoadUnknownKey`: a file whose line 3 is `imagez: x`; assert `*Error{File: "config/shop.yml", Line: 3}` and `Message` contains `unknown key "imagez"`.
`TestLoadBadYAML`: unparsable YAML; assert `*Error` with the file and the parser's line.

- [ ] **Step 2: Run** `cd kaji && go test ./appconfig/` — expect FAIL (undefined: Load).

- [ ] **Step 3: Implement `Load`** with `go.yaml.in/yaml/v3`, decoding into `yaml.Node` first so every error carries a line, then into private structs with `KnownFields(true)`. Keep role and accessory order from the mapping node (not a Go map). Apply defaults (`/up`, `30s`, `root`, `22`).

- [ ] **Step 4: Run** `cd kaji && go test ./appconfig/` — expect PASS.

- [ ] **Step 5: Commit** `feat(kaji): load Meridian app configs`

### Task 2: `appconfig`: destination overlays, validation, helpers

**Files:**
- Create: `kaji/appconfig/merge.go`, `kaji/appconfig/validate.go`
- Modify: `kaji/appconfig/load.go`
- Test: `kaji/appconfig/merge_test.go`, `kaji/appconfig/validate_test.go`

**Interfaces:**
- Consumes: Task 1's `Load`, `Config`, `Error`.
- Produces: `func (c *Config) Secrets() []string` (every secret name in env, role env, accessory env and `registry.password`, sorted, unique); `func (c *Config) Hostnames() []string` (every `http.hosts`, unique, in order); `func (c *Config) Hosts() []string` (every role host, unique, in order); `func ValidVersion(v string) bool`.

- [ ] **Step 1: Write the failing tests**

`TestOverlayMerges`: base sets `servers.web.hosts: [a]` and `env.clear: {A: "1", B: "2"}`; `shop.production.yml` sets `servers.web.hosts: [b, c]` and `env.clear: {B: "3"}`. Load with `"production"`: `Roles[0].Hosts == ["b","c"]`, `Env.Clear == {A:"1", B:"3"}`, `Destination == "production"`.
`TestOverlayMissingIsError`: destination `"staging"` with no `shop.staging.yml` → `*Error` naming `config/shop.staging.yml`.
`TestOverlayErrorNamesOverlay`: unknown key in the overlay → `Error.File` is the overlay's path with its line.
`TestValidate` (table): image with a tag (`ghcr.io/a/b:1`) → error naming `image`; no roles → error; role without hosts → error; HTTP role without `port` → error; app `Shop` (uppercase) → error; accessory image without a tag → error; a role name 41 characters long → error.
`TestSecrets`: names from `env.secret`, a role's `env.secret`, an accessory's `env.secret` and `registry.password`, deduplicated and sorted.
`TestValidVersion`: `v42`, `1.2.3`, `abc_def` pass; `""`, `-x`, `a b`, 129 characters fail.

- [ ] **Step 2: Run** `cd kaji && go test ./appconfig/` — expect FAIL.

- [ ] **Step 3: Implement** the overlay as a merge of the two `yaml.Node` trees before decoding (mapping nodes merge by key recursively; everything else replaces), keeping each node's origin file for errors. Validation runs after decoding and returns the first `*Error`, with the line of the offending key.

- [ ] **Step 4: Run** `cd kaji && go test ./appconfig/` — expect PASS.

- [ ] **Step 5: Commit** `feat(kaji): destination overlays and config validation`

### Task 3: Torii: routing table, proxy and request log

**Files:**
- Create: `torii/go.mod`, `torii/internal/router/table.go`, `torii/internal/router/proxy.go`, `torii/internal/accesslog/accesslog.go`
- Test: `torii/internal/router/table_test.go`, `torii/internal/router/proxy_test.go`, `torii/internal/accesslog/accesslog_test.go`

**Interfaces:**
- Produces:
  - `type Service struct { Name, Target string; Hosts []string; TLS bool; LogRequestHeaders []string }` (JSON tags snake_case; it is also the state file's record)
  - `type Target struct { Addr string }` with `Acquire() (release func())` and `Drain(ctx context.Context) error` (waits until no request holds it)
  - `type Table struct` with `func NewTable() *Table`, `Lookup(host string) (Service, *Target, bool)` (host without port, case-insensitive), `Swap(s Service) (old *Target)`, `Remove(name string) (old *Target, ok bool)`, `Services() []Service` (sorted by name), `TLSHosts() []string`
  - `func NewProxy(t *Table, log *accesslog.Logger) http.Handler`
  - `accesslog.New(w io.Writer) *Logger`; `(*Logger).Request(r *http.Request, s Service, status int, respBytes int64, took time.Duration)`

- [ ] **Step 1: Write the failing tests**

`TestTableSwapReplacesTarget`: Swap `shop-web` with target `a:3000` then `b:3000`; second Swap returns the `*Target` for `a:3000`; Lookup(`Shop.Example.com:443`) finds `b:3000`.
`TestTableHostMovesBetweenServices`: a host swapped onto a second service no longer resolves to the first.
`TestProxyRoutes`: two `httptest` backends; requests to host `x.test` reach backend 1 with `X-Forwarded-For`, `X-Forwarded-Proto`, `X-Forwarded-Host` set; unknown host → 404.
`TestAccessLogShape`: one request through the proxy writes exactly one line that decodes to the Global Constraints fields, with `msg == "Request"`, `service == "shop-web"`, `target == "<backend addr>"`, `duration` a JSON integer, and `req_cf_ray` present when `LogRequestHeaders` is `["Cf-Ray"]` and the request carries it.

- [ ] **Step 2: Run** `cd torii && go test ./...` — expect FAIL.

- [ ] **Step 3: Implement.** The table holds an `atomic.Pointer` to an immutable snapshot (host → name, name → service and `*Target`); writers take a mutex and publish a new snapshot. The proxy is `httputil.ReverseProxy` with `Rewrite`, holding `Target.Acquire()` for the whole request, including streaming bodies.

- [ ] **Step 4: Run** `cd torii && go test -race ./...` — expect PASS.

- [ ] **Step 5: Commit** `feat(torii): routing table, proxy and request log`

### Task 4: Torii: health check and zero-downtime deploy

**Files:**
- Create: `torii/internal/health/health.go`, `torii/internal/router/deploy.go`
- Test: `torii/internal/health/health_test.go`, `torii/internal/router/deploy_test.go`

**Interfaces:**
- Consumes: Task 3's `Table`, `Service`, `Target`.
- Produces:
  - `health.Wait(ctx context.Context, c *http.Client, url string, interval, timeout time.Duration) error` (2xx or 3xx passes; error message carries the last status or transport error)
  - `type DeployOptions struct { HealthPath string; HealthTimeout, DrainTimeout, Interval time.Duration }`
  - `func (t *Table) Deploy(ctx context.Context, s Service, o DeployOptions, c *http.Client) error`: waits for health on `http://<s.Target><HealthPath>`, swaps, then drains the old target up to `DrainTimeout` before returning

- [ ] **Step 1: Write the failing tests**

`TestWaitPassesAfterFailures`: a server that answers 503 twice then 200 → nil within the timeout.
`TestWaitTimesOut`: always 500 → error containing `500` after about the timeout.
`TestDeployHealthFailureKeepsOld`: serving `a`; deploying unhealthy `b` returns an error and Lookup still gives `a`.
`TestDeployDrainsInFlight`: a slow request (500 ms handler) on `a` is in flight; Deploy to healthy `b` returns only after that request completes with 200; new requests during the drain go to `b`.

- [ ] **Step 2: Run** `cd torii && go test ./internal/...` — expect FAIL.

- [ ] **Step 3: Implement** as specified; a drain that outlasts `DrainTimeout` returns nil and logs it (the old container is Kaji's to stop).

- [ ] **Step 4: Run** `cd torii && go test -race ./internal/...` — expect PASS.

- [ ] **Step 5: Commit** `feat(torii): health-checked switches that drain the old target`

### Task 5: Torii: control socket, CLI and state

**Files:**
- Create: `torii/internal/control/server.go`, `torii/internal/control/client.go`, `torii/internal/state/state.go`
- Test: `torii/internal/control/control_test.go`, `torii/internal/state/state_test.go`

**Interfaces:**
- Consumes: Task 4's `Table.Deploy`, `DeployOptions`.
- Produces:
  - `type DeployRequest struct { Target string; Hosts []string; TLS bool; HealthPath string; HealthTimeout, DrainTimeout string; LogRequestHeaders []string }` (durations as Go duration strings)
  - HTTP on the unix socket: `PUT /services/{name}` (body DeployRequest; 200, or 422 with `{"error": "..."}` when the health check fails), `DELETE /services/{name}` (204, 404), `GET /services` (200, `[]router.Service`)
  - `control.NewServer(t *router.Table, statePath string) http.Handler`; `control.Dial(socket string) *Client` with `Deploy(ctx, name string, r DeployRequest) error`, `Remove(ctx, name string) error`, `List(ctx) ([]router.Service, error)`
  - `state.Save(path string, s []router.Service) error` (write `path.tmp`, fsync, rename); `state.Load(path string) ([]router.Service, error)` (missing file → empty, nil)

- [ ] **Step 1: Write the failing tests**

`TestControlDeployListRemove`: a server on a socket in `t.TempDir()`, a healthy `httptest` backend; Deploy, List shows it, Remove, List is empty.
`TestControlDeployUnhealthy`: 422 and the client returns an error carrying the message.
`TestStateSurvivesRestart`: deploy through the server, build a new Table from `state.Load` of the same path, Lookup finds the target.
`TestStateSaveIsAtomic`: after Save, no `*.tmp` remains, and the file decodes.

- [ ] **Step 2: Run** `cd torii && go test ./internal/...` — expect FAIL.

- [ ] **Step 3: Implement**; the server saves state after every successful change and serialises changes with one mutex so two deploys never interleave saves.

- [ ] **Step 4: Run** `cd torii && go test -race ./internal/...` — expect PASS.

- [ ] **Step 5: Commit** `feat(torii): control socket, client and saved state`

### Task 6: Torii: TLS, `torii` command and image

**Files:**
- Create: `torii/internal/tlsconf/tlsconf.go`, `torii/cmd/torii/main.go`, `torii/Dockerfile`
- Test: `torii/internal/tlsconf/tlsconf_test.go`, `torii/cmd/torii/main_test.go`

**Interfaces:**
- Consumes: Tasks 3–5.
- Produces: `tlsconf.Manager(t *router.Table, cacheDir string) *autocert.Manager` (HostPolicy allows exactly `t.TLSHosts()`); `tlsconf.Redirect(t *router.Table, next http.Handler) http.Handler` (for a TLS service: 308 to `https://` with the same host, path and query; ACME paths pass through via `Manager.HTTPHandler`). Commands: `torii run [--http :80] [--https :443] [--socket /run/torii/torii.sock] [--state /var/lib/torii/state.json]`, `torii deploy <service> --target <addr> --host <h>... [--tls] [--health-path] [--health-timeout] [--drain-timeout] [--log-request-header <h>...]`, `torii remove <service>`, `torii list`, `torii version`.

- [ ] **Step 1: Write the failing tests**

`TestHostPolicy`: allows a TLS service's host, refuses a non-TLS service's host and an unknown host.
`TestRedirect`: `http://shop.test/a?b=1` for a TLS service → 308 to `https://shop.test/a?b=1`; for a non-TLS service → proxied; `/.well-known/acme-challenge/x` → not redirected.
`TestDeployCommandArgs`: parsing `torii deploy shop-web --target abc:3000 --host a.test --host b.test --tls` yields the expected `DeployRequest`.

- [ ] **Step 2: Run** `cd torii && go test ./...` — expect FAIL.

- [ ] **Step 3: Implement.** `run` loads state, serves the control socket (mode 0600), :80 (`Redirect` around the proxy) and :443 (`tls.Config{GetCertificate: manager.GetCertificate, NextProtos: h2, http/1.1}`), and shuts down gracefully on SIGTERM within 30s. Dockerfile: build `CGO_ENABLED=0 go build -trimpath -ldflags "-X main.version=$VERSION"` on `golang:1.27`, copy to `/usr/local/bin/torii` on `gcr.io/distroless/static`, `ENTRYPOINT ["torii"]`, `CMD ["run"]`.

- [ ] **Step 4: Run** `cd torii && go test -race ./... && docker build -t torii-test torii` — expect PASS and an image.

- [ ] **Step 5: Commit** `feat(torii): TLS, the torii command and its image`

### Task 7: Kaji: SSH connections

**Files:**
- Create: `kaji/internal/remote/ssh.go`, `kaji/internal/remote/auth.go`
- Test: `kaji/internal/remote/ssh_test.go`

**Interfaces:**
- Consumes: `appconfig.SSH`.
- Produces: `type Auth struct { KeyPEM string; AgentSock string; Home string }` with `AuthFromEnv(getenv func(string) string) Auth`; `func Dial(ctx context.Context, host string, cfg appconfig.SSH, repoRoot string, a Auth, out io.Writer) (*Host, error)`; `(*Host).DialDocker(ctx context.Context) (net.Conn, error)` (direct-streamlocal to `/var/run/docker.sock`); `(*Host).Close() error`.

- [ ] **Step 1: Write the failing tests** against an in-process SSH server built with `x/crypto/ssh` on `127.0.0.1:0` that accepts one key and serves `direct-streamlocal@openssh.com` to a unix socket of the test's own.

`TestDialWithKeyPEM`: connects and `DialDocker` reaches the test socket.
`TestKnownHostsStrict`: `cfg.KnownHosts` naming a file with a different key → error mentioning the host and "host key".
`TestUnknownHostTrusted`: no known_hosts anywhere → connects and writes `kaji: trusting <host> <SHA256 fingerprint>` to `out`.
`TestAuthOrder`: `KAJI_SSH_KEY` wins over `SSH_AUTH_SOCK`, which wins over `~/.ssh/id_ed25519` under `Home`.

- [ ] **Step 2: Run** `cd kaji && go test ./internal/remote/` — expect FAIL.

- [ ] **Step 3: Implement** with `ssh.Dial`-equivalent over `net.Dialer.DialContext`, `knownhosts.New`, `agent.NewClient`; `DialDocker` is `client.Dial("unix", "/var/run/docker.sock")`. 15s connect timeout.

- [ ] **Step 4: Run** `cd kaji && go test -race ./internal/remote/` — expect PASS.

- [ ] **Step 5: Commit** `feat(kaji): SSH connections with pinned or announced host keys`

### Task 8: Kaji: Docker Engine API client

**Files:**
- Create: `kaji/internal/docker/client.go`, `kaji/internal/docker/types.go`
- Test: `kaji/internal/docker/client_test.go`

**Interfaces:**
- Produces:
  - `func New(dial func(ctx context.Context) (net.Conn, error)) *Client` (API version path `/v1.47`)
  - `type Container struct { ID, Name, Image, ImageID, State, Health string; Labels map[string]string; Created time.Time }` (`Name` without the leading slash)
  - `type ContainerSpec struct { Image string; Cmd []string; Env []string; Labels map[string]string; Volumes []string; Ports []string; Network string; Restart string }`
  - `type RegistryAuth struct { Server, Username, Password string }`
  - Methods: `Ping(ctx) error`, `EnsureNetwork(ctx, name string) error`, `Pull(ctx, ref string, a *RegistryAuth) error` (reads the progress stream to the end and fails on an `error` message in it), `ImageID(ctx, ref string) (string, error)` (`GET /images/{ref}/json`, its `Id`), `Create(ctx, name string, s ContainerSpec) (id string, err error)` (a name conflict returns `ErrNameTaken`), `Start(ctx, id string) error`, `Stop(ctx, id string, timeout time.Duration) error`, `Remove(ctx, id string) error`, `Rename(ctx, id, name string) error`, `Inspect(ctx, idOrName string) (Container, error)` (missing returns `ErrNotFound`), `List(ctx, labels map[string]string, all bool) ([]Container, error)`, `Exec(ctx, container string, cmd []string) (exitCode int, output string, err error)`
  - `var ErrNotFound, ErrNameTaken error`

- [ ] **Step 1: Write the failing tests** against an `httptest.Server` listening on a unix socket in `t.TempDir()` that records requests and replays fixtures (JSON copied from Docker Engine API v1.47 responses).

`TestPullSendsAuth`: `X-Registry-Auth` is base64url JSON with `username`, `password`, `serveraddress`; a stream ending in `{"error":"denied"}` returns an error containing `denied`.
`TestCreateConflict`: a 409 → `errors.Is(err, ErrNameTaken)`.
`TestCreateSpec`: the body has `HostConfig.RestartPolicy.Name == "unless-stopped"`, binds from `Volumes`, port bindings from `Ports` (`127.0.0.1:5432:5432` form), `NetworkingConfig` for `meridian`.
`TestListFiltersByLabel`: the query has `filters={"label":["service=shop","role=web"]}` and `all=1`.
`TestExecReturnsExitCode`: create exec, start (demultiplex the stream), inspect → exit code 3 and the output.

- [ ] **Step 2: Run** `cd kaji && go test ./internal/docker/` — expect FAIL.

- [ ] **Step 3: Implement** with `net/http` (`Transport.DialContext` ignores the address and calls `dial`).

- [ ] **Step 4: Run** `cd kaji && go test -race ./internal/docker/` — expect PASS.

- [ ] **Step 5: Commit** `feat(kaji): a small Docker Engine API client`

### Task 9: Kaji: names and the deploy planner

**Files:**
- Create: `kaji/internal/deploy/names.go`, `kaji/internal/deploy/plan.go`
- Test: `kaji/internal/deploy/plan_test.go`

**Interfaces:**
- Consumes: `appconfig.Config`, `docker.Container`.
- Produces:
  - `func ContainerName(app, role, destination, version string) string`; `func Service(app, role, destination string) string` (`<app>-<role>[-<destination>]`, Torii's service name); `func Labels(app, role, destination, version string) map[string]string`; `func LockName(app, destination string) string`
  - `type RolePlan struct { Role appconfig.Role; Name string; Keep bool; Rename *docker.Container; Stop []docker.Container; Prune []docker.Container }`
  - `func Plan(cfg *appconfig.Config, host, version, imageID string, existing []docker.Container) []RolePlan` (roles on that host only, config order; `existing` is every container carrying `service=<app>` and the role's labels)

- [ ] **Step 1: Write the failing tests**

`TestNames`: `ContainerName("shop","web","production","v42") == "shop-web-production-v42"`, `ContainerName("shop","web","","v42") == "shop-web-v42"`, `LockName("shop","") == "kaji-lock-shop"`; `Labels` has `destination: ""` when none.
`TestPlanSameVersionKeeps`: a running container with the target name and `ImageID` → `Keep == true`, nothing to rename or stop.
`TestPlanSameNameOtherImage`: same name, different `ImageID` → `Rename` set, `Keep == false`.
`TestPlanStopsAndPrunes`: running `v40`, `v41`, and stopped `v30`–`v39` → `Stop` is `v40`,`v41` (running ones not the new name); `Prune` is the stopped ones beyond the newest 5 by `Created`, counting the ones about to be stopped.
`TestPlanOnlyRolesOnHost`: a host listed under `web` only gets one RolePlan.

- [ ] **Step 2: Run** `cd kaji && go test ./internal/deploy/` — expect FAIL.

- [ ] **Step 3: Implement** as pure functions; no I/O.

- [ ] **Step 4: Run** `cd kaji && go test -race ./internal/deploy/` — expect PASS.

- [ ] **Step 5: Commit** `feat(kaji): container names and the deploy planner`

### Task 10: Kaji: the deploy runner

**Files:**
- Create: `kaji/internal/deploy/run.go`, `kaji/internal/deploy/lock.go`, `kaji/internal/deploy/fake_test.go`
- Test: `kaji/internal/deploy/run_test.go`

**Interfaces:**
- Consumes: Tasks 2, 8, 9; Task 5's `torii deploy` command line.
- Produces:
  - `type Docker interface` with the `*docker.Client` methods `EnsureNetwork, Pull, ImageID, Create, Start, Stop, Remove, Rename, Inspect, List, Exec` (the fake in `fake_test.go` implements it in memory)
  - `type Options struct { Version, ToriiImage, Holder string; Parallel int; Getenv func(string) string; Connect func(ctx context.Context, host string) (Docker, func() error, error); Out io.Writer; Settle time.Duration }`
  - `func Run(ctx context.Context, cfg *appconfig.Config, o Options) error`; the error lists every failed host as `<host>: <reason>`
  - `func ReleaseLock(ctx context.Context, d Docker, app, destination string) error`

- [ ] **Step 1: Write the failing tests** with the fake Docker; `Exec` on `torii` records the command and answers exit 0, or a scripted non-zero.

`TestRunMissingSecrets`: two secrets unset → error naming both; `Connect` never called.
`TestRunHappyPath`: one HTTP role, one worker role, two hosts → on each host: lock created then removed, network ensured, `torii` created only if absent, pull with registry auth from `Getenv(cfg.Registry.Password)`, new containers created with `Labels(...)` and env `NAME=value` for clear and secret vars, `torii deploy shop-web --target <short id>:3000 --host shop.example.com --tls --health-path /up --health-timeout 30s` executed, old version stopped.
`TestRunHealthFailureKeepsOld`: `torii deploy` exits 1 with output `health check failed` → new container stopped and removed, old not stopped, lock released, error contains the host and `health check failed`.
`TestRunLockHeld`: lock name taken (Create returns `ErrNameTaken`, Inspect gives holder labels `meridian.lock.holder=ci-123`, `meridian.lock.since=<RFC3339>`) → error names `ci-123` and the time; nothing else happens on that host.
`TestRunWorkerMustStayUp`: a worker that is `exited` after `Settle` → failure for that host, cleaned up as above.
`TestRunParallelLimit`: 25 hosts, `Parallel: 10` → at most 10 `Connect`s outstanding at once.
`TestReleaseLock`: removes the lock container; a missing lock is not an error.

- [ ] **Step 2: Run** `cd kaji && go test ./internal/deploy/` — expect FAIL.

- [ ] **Step 3: Implement** the per-host sequence from the spec ("Kaji deploy, per host", steps 4–9). The lock is a created-not-started container from `ToriiImage` named `LockName`, with labels `meridian.lock.holder` and `meridian.lock.since`; it is removed with `defer` on every path. Torii's container: image `ToriiImage`, name `torii`, ports `80:80`, `443:443`, volumes `torii_state:/var/lib/torii` and `torii_run:/run/torii`, network `meridian`.

- [ ] **Step 4: Run** `cd kaji && go test -race ./internal/deploy/` — expect PASS.

- [ ] **Step 5: Commit** `feat(kaji): deploy with a lock, a health-checked switch and cleanup`

### Task 11: Kaji: accessories and Torii upgrades

**Files:**
- Create: `kaji/internal/deploy/accessory.go`, `kaji/internal/deploy/torii.go`
- Test: `kaji/internal/deploy/accessory_test.go`, `kaji/internal/deploy/torii_test.go`

**Interfaces:**
- Consumes: Task 10's `Docker`, `Options`.
- Produces: `func AccessoryUp(ctx, cfg *appconfig.Config, name string, o Options) error` (per host: start if absent; replace when image, env, ports, volumes or cmd differ, read from labels `meridian.accessory.hash`; leave alone when equal); `func AccessoryDown(ctx, cfg, name string, o Options) error` (stop and remove; volumes kept); `func ToriiUpgrade(ctx, cfg, o Options) error` (per host: pull `ToriiImage`, replace `torii` if its image differs, keep both volumes).

- [ ] **Step 1: Write the failing tests**

`TestAccessoryUpIdempotent`: second `AccessoryUp` with the same config creates nothing.
`TestAccessoryUpReplacesOnChange`: a changed env value → old stopped and removed, new created with the new hash; volume binds unchanged.
`TestAccessoryLabels`: name `shop-db`, label `service=shop-db`, no `role` label (so the agent sees an accessory).
`TestAccessoryUnknownName`: error listing the accessories that exist.
`TestToriiUpgradeSkipsCurrent`: same image → no stop.

- [ ] **Step 2: Run** `cd kaji && go test ./internal/deploy/` — expect FAIL.

- [ ] **Step 3: Implement**; the hash is SHA-256 over the accessory's resolved spec, including secret values, so a rotated secret replaces it.

- [ ] **Step 4: Run** `cd kaji && go test -race ./internal/deploy/` — expect PASS.

- [ ] **Step 5: Commit** `feat(kaji): accessories and Torii upgrades`

### Task 12: Kaji: the `kaji` command and `kaji import`

**Files:**
- Create: `kaji/cmd/kaji/main.go`, `kaji/internal/kamalimport/convert.go`
- Test: `kaji/cmd/kaji/main_test.go`, `kaji/internal/kamalimport/convert_test.go`, `kaji/internal/kamalimport/testdata/` (copy `config/deploy.yml` from this repo and `server/internal/templates/kamal/app.yml` rendered with sample values)

**Interfaces:**
- Consumes: everything above.
- Produces: commands `kaji deploy -c <config> [-d <destination>] --version <v> [--parallel N] [--holder <s>]`, `kaji accessory up|down <name> -c … [-d …]`, `kaji torii upgrade -c … [-d …]`, `kaji lock release -c … [-d …]`, `kaji import <kamal deploy.yml> [-o <out.yml>]`, `kaji check -c … [-d …]` (load and validate only; prints `ok` or the `*Error`), `kaji version`. Config paths are relative to the repository root, found by walking up to `.git`. `--holder` defaults to `$GITHUB_RUN_ID` when set, else `user@hostname`. `ToriiImage` is `ghcr.io/bigint/meridian-torii:<kaji version>`. Exit codes: 0 success, 1 deploy failure, 2 usage or config error.
- `func kamalimport.Convert(src []byte) (out []byte, warnings []string, err error)`: maps `service`→`app`, `image`, `servers` (list form → role `web`; map form keeps roles), `proxy.host/hosts/app_port/ssl/healthcheck.path` → the web role's `http` and `port`, `proxy.logging.request_headers` → `log_request_headers`, `env.clear/secret`, `registry` (`password: [NAME]` → `password: NAME`), `ssh.user/port`, `volumes`, `labels`, `accessories` (`host` → `hosts: [host]`, `port` → `ports`, `env`, `volumes`, `cmd`). ERB tags, `builder`, `aliases`, `hooks` and any other key become warnings, not output.

- [ ] **Step 1: Write the failing tests**

`TestCheckReportsLine`: `kaji check` on a config with an unknown key exits 2 and prints `config/shop.yml:3: unknown key "imagez"`.
`TestDeployRequiresVersion`: missing or invalid `--version` exits 2.
`TestImportMeridianOwnConfig`: converting this repo's `config/deploy.yml` gives `app: meridian`, a `web` role with `http.hosts: [meridian.example.com]`, `tls: true`, `volumes: ["meridian_storage:/meridian/storage"]`, and warnings for `builder` and `aliases`; the output passes `appconfig.Load`.
`TestImportERBWarns`: a value containing `<%=` is dropped with a warning naming its key.

- [ ] **Step 2: Run** `cd kaji && go test ./...` — expect FAIL.

- [ ] **Step 3: Implement** with the standard `flag` package, one `FlagSet` per subcommand.

- [ ] **Step 4: Run** `cd kaji && go test -race ./... && go vet ./...` — expect PASS.

- [ ] **Step 5: Commit** `feat(kaji): the kaji command and import from Kamal configs`

### Task 13: CI and release

**Files:**
- Modify: `bin/ci` (add Kaji and Torii steps beside the Agent ones), `.github/workflows/release.yml` (build and push `ghcr.io/bigint/meridian-torii:<tag>` for amd64 and arm64; attach `kaji` binaries for linux/amd64, linux/arm64, darwin/arm64 to the GitHub release), `.github/workflows/ci.yml` only if it doesn't already run `bin/ci`
- Test: the CI run itself

- [ ] **Step 1: Add steps** to `bin/ci`: for each of `kaji` and `torii`, `gofmt -l .` empty, `go vet ./...`, `staticcheck ./...`, `govulncheck ./...`, `go test -race ./...`.
- [ ] **Step 2: Run** `bin/ci` — expect every step ✓.
- [ ] **Step 3: Add the release jobs**, versioned from the tag with `-ldflags "-X main.version=<tag>"` for both binaries.
- [ ] **Step 4: Commit** `ci: check and release Kaji and Torii`

### Task 14: Lab: a real deploy with Kaji

**Files:**
- Create: `lab/kaji/shop.yml` (one site from `SITES` in `bin/lab`, two lab servers, an `http` role on a test hostname with `tls: false`), `script/kaji-smoke.sh`
- Modify: `bin/lab` (a `kaji` subcommand: build `kaji` and the Torii image locally, push Torii to the lab registry, run `kaji deploy` from the host against the lab servers using `lab/.secrets/id_ed25519`), `lab/README.md` (a short section on it)

- [ ] **Step 1: Write `script/kaji-smoke.sh`**: deploy version A; start a loop of `curl` requests through one server's Torii (via `docker exec` on the lab network) recording every status; deploy version B; stop the loop. Pass when every status is 200 and the last responses come from B. Then deploy a version whose image fails health and assert B still answers and `kaji` exited 1.
- [ ] **Step 2: Run** `bin/lab up && bin/lab kaji && script/kaji-smoke.sh` — expect `PASS` with zero non-200 responses.
- [ ] **Step 3: Run** `bin/lab agents` and open Meridian's board — expect the lab app's containers listed with their versions (the agent's existing `classify` reads Kaji's names and labels).
- [ ] **Step 4: Commit** `test(lab): deploy with Kaji and check the switch drops nothing`

### Task 15: Record the decision

**Files:**
- Modify: `contributing/decisions.md` (append `## 59. Kaji and Torii replace Kamal`), `CHANGELOG.md` (an Unreleased entry)

- [ ] **Step 1: Write decision 59** in the file's style: what replaces what, why (one deploy path Meridian owns, in Go; Ruby leaves the image in plan B), the four decisions from the spec, and that it supersedes decision 55's last sentences about Kamal parsing configs.
- [ ] **Step 2: Commit** `docs: decision 59, Kaji and Torii replace Kamal`

---

## After this plan

Plan B rewires the product: the server loads configs with `kaji/appconfig` (replacing `server/internal/kamalconfig` and `parser/`, and Ruby in the Dockerfile), the templates and CI workflow run `kaji deploy`, tunnels use `kaji accessory`, the agent recognises `torii` as the proxy, and the docs, glossary and README drop Kamal.
