# Kaji and Torii, plan B: Meridian runs on Kaji Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Meridian reads, writes, checks and deploys Kaji configs instead of Kamal ones. The server parses with `kaji/appconfig` in-process, every template and generated command uses Kaji, the agent treats `torii` as the proxy, Ruby and `parser/` leave the repository and the image, and the docs, lab and Meridian's own deploy say Kaji and Torii.

**Architecture:** A new server package `internal/appconfigs` wraps `appconfig.Load`. It keeps the shape of the old `kamalconfig.Result`, so sync, limits and the actions change their import and little else. The subprocess, sudo, parse user and parse-failure backoff go away, because a Go parse can't hang or escape. The server module requires the `kaji` module through a `replace ../kaji`. Templates move from `templates/kamal/` to `templates/kaji/` and are written in the new format. A test loads every rendered template through `appconfig.Load`, so Meridian never proposes a config Kaji would reject.

**Tech Stack:** Go 1.27, `github.com/bigint/meridian/kaji/appconfig`, sqlc, oapi-codegen, Next.js (copy and generated API types only), Mintlify docs, GitHub Actions.

**Spec:** `contributing/specs/2026-12-02-kaji-torii-design.md` (section "Out of scope here (plan B)" is this plan's scope; plan A built `kaji/` and `torii/`).

## Global Constraints

- Clean break: no Kamal fallback. A Kamal config in an infra repository becomes that config's error ("unknown key …"), and its app is kept until the config parses, as today. `kaji import` is the migration path, and the docs say so.
- Kamal is named only where Meridian tells people how to leave it: `kaji import`, the migration guide, the CHANGELOG entry and `contributing/decisions.md` history. No new identifier, API field, message or UI copy says Kamal.
- Proxy container name `torii`; network `meridian`; route target for Cloudflare Tunnel `http://torii:80`.
- Container names and labels are unchanged (spec decision 4), so the agent's snapshot JSON and the server's ingest are unchanged except for the proxy's name.
- Config files: `<dir>/<app>.yml`, overlay `<dir>/<app>.<destination>.yml`, version `<dir>/<app>[.<destination>].version`. The server's existing `ConfigPaths`, `DestinationPath` and `VersionPath` already produce these, so they stay.
- Default config glob for new projects: `config/*.yml`.
- Secrets the generated workflow and templates name: `REGISTRY_PASSWORD` (registry), `KAJI_SSH_KEY` (deploy key, PEM), `SECRET_KEY_BASE` (Rails), `MERIDIAN_TOKEN` (agent), and the tunnel's token secret as today.
- Kaji in CI is downloaded from `https://github.com/bigint/meridian/releases/download/<kaji_version>/kaji-linux-<amd64|arm64>` and checked against `checksums.txt` from the same release. `<kaji_version>` is Meridian's own `MERIDIAN_VERSION`; when that is `dev`, the workflow uses `latest` (`releases/latest/download/…`).
- Config error class for a config `appconfig` rejects: `"appconfig.Error"`. For one Meridian refuses (limits): the existing `"Meridian::ConfigError"`.
- Existing suites stay green: `cd server && go test -race ./...`, `cd agent && go test -race ./...`, `cd kaji && go test -race ./...`, `cd web && pnpm typecheck && pnpm lint && pnpm test`, `bin/ci`. `gofmt -l .` is empty in every module.

## Review Focus

1. **An infra repository still on Kamal configs.** Expect: the sync records one `appconfig.Error` per config, naming the file and line of the first unknown key (`service`). Apps, deploys and releases are kept, and the project page shows the errors. No panic, no deleted apps. Test: Task 3 `TestSyncKamalConfigKeepsApps`.
2. **A destination overlay with no base file, or a base `config/shop.yml` next to an unrelated `config/known_hosts.yml`.** Expect: `ConfigPaths` pairs only real overlays. A stray YAML file matched by `config/*.yml` becomes its own config error, not a crash and not an overlay. Test: Task 3 `TestSyncStrayYAMLIsConfigError`.
3. **An accessories-only config** (the tunnel's edge config, the agent's config). Expect: it loads, the app gets kind `accessories`, the board leaves it out, and `kaji deploy` on it fails with "only accessories: use kaji accessory up". Tests: Task 1 `TestLoadAccessoriesOnly`, `TestDeployRefusesAccessoriesOnly`.
4. **A server mid-migration that still runs `kamal-proxy`.** Expect: the agent reports it as an accessory-less unknown container (dropped), not as the proxy. The traffic views show "no proxy" for that server until Torii runs there, and nothing errors. Test: Task 6 `TestClassifyKamalProxyIsNotProxy`.
5. **A generated config that Kaji would reject** (New app, tunnel setup, connector change, agent install). Expect: none can be rendered invalid. Every template output loads through `appconfig.Load` in a test with realistic values, including a tunnel and a destination. Test: Task 4 `TestTemplatesLoad`.

---

### Task 1: `appconfig` accepts accessories-only configs

The edge (Cloudflare Tunnel) and agent configs run only accessories, and plan A's validation requires a role and an image. This amends the spec's config format.

**Files:**
- Modify: `kaji/appconfig/validate.go`, `kaji/cmd/kaji/main.go` (deploy refusal), `contributing/specs/2026-12-02-kaji-torii-design.md` (one line under "Config format")
- Test: `kaji/appconfig/validate_test.go`, `kaji/cmd/kaji/main_test.go`

**Interfaces:**
- Produces: `func (c *Config) AccessoriesOnly() bool` (no roles and at least one accessory). With no roles, `servers` and `image` may be omitted. With roles, both stay required.

- [ ] **Step 1: Write the failing tests.** `TestLoadAccessoriesOnly`: a file with only `app: edge` and one accessory loads, `AccessoriesOnly()` is true, and `Image == ""`. `TestLoadNothingToRun`: `app: x` alone → `*Error` at `app` with "needs servers or accessories". `TestDeployRefusesAccessoriesOnly`: `run([]string{"deploy","-c",path,"--version","v1"}, …)` returns exit 1, and stderr contains `only accessories: use kaji accessory up`.
- [ ] **Step 2: Run** `cd kaji && go test ./appconfig/ ./cmd/kaji/`. Expect FAIL.
- [ ] **Step 3: Implement.** In `validate`, the "at least one role" and "image is required" checks apply only when `len(c.Roles) > 0 || len(c.Accessories) == 0`. In the spec, add after "Unknown keys are errors.": "A config with no `servers` may omit `image`; it runs only accessories, and `kaji deploy` refuses it."
- [ ] **Step 4: Run** `cd kaji && go test -race ./...`. Expect PASS.
- [ ] **Step 5: Commit** `feat(kaji): configs that run only accessories`

### Task 2: Server package `appconfigs`

**Files:**
- Create: `server/internal/appconfigs/appconfigs.go`
- Modify: `server/go.mod`, `server/go.sum` (`require github.com/bigint/meridian/kaji v0.0.0` + `replace github.com/bigint/meridian/kaji => ../kaji`), `Dockerfile` server stage (copy `kaji/go.mod kaji/go.sum` before `go mod download`, then `kaji/` beside `server/`), `.github/workflows/ci.yml` (cache key includes `kaji/go.sum` for the server job)
- Test: `server/internal/appconfigs/appconfigs_test.go`, `server/internal/appconfigs/appconfigstest/appconfigstest.go` (replaces `kamalconfigtest`)

**Interfaces:**
- Produces:
  - `type Entry struct { Path string; Destination *string }` (same JSON tags as `kamalconfig.Entry`)
  - `type Result struct { Path string; Destination *string; Service, Image string; Roles store.Roles; Accessories store.Accessories; Hostnames, Secrets store.Strings; Labels map[string]string; Error *store.ConfigError }`
  - `type Parser struct{}` with `func (Parser) Parse(ctx context.Context, files map[string]string, entries []Entry) ([]Result, error)`. The only error it returns is `ctx.Err()`; each config's problem is that result's `Error`.
  - `const ErrorClass = "appconfig.Error"`
  - Mapping: `Service = cfg.App`; `Image = cfg.Image`; `Roles[i] = store.Role{Name, Hosts, Proxy: role.HTTP != nil}`; `Accessories[i] = store.Accessory{Name, Service: cfg.App+"-"+Name, Image, Hosts, Secrets: a.Env.Secret}`; `Hostnames = cfg.Hostnames()`; `Secrets = cfg.Secrets()`; `Labels = cfg.Labels`. An `*appconfig.Error` maps to `ConfigError{Class: ErrorClass, Message, File, Line}`, with `Line` nil when 0.
  - `appconfigstest`: whatever helpers the sync and actions tests used from `kamalconfigtest`, with the same names, built on `Parser`.

- [ ] **Step 1: Write the failing tests.** `TestParseMapsConfig`: the spec's example config (`config/shop.yml`) gives `Service "shop"`, `Roles == [{web,[web-1.example.com],true},{jobs,[web-1.example.com],false}]`, `Accessories[0].Service == "shop-db"`, `Hostnames == ["shop.example.com"]`, and `Secrets == ["POSTGRES_PASSWORD","REGISTRY_PASSWORD","SECRET_KEY_BASE"]`. `TestParseDestination`: the entry with `"production"` merges `config/shop.production.yml`. `TestParseErrorPerConfig`: two entries, the first with `service: shop` (a Kamal key). Result 0 has `Error.Class == "appconfig.Error"`, `*Error.File == "config/shop.yml"` and `*Error.Line == 1`; result 1 parses. `TestParseCancelled`: a cancelled ctx returns `context.Canceled`.
- [ ] **Step 2: Run** `cd server && go test ./internal/appconfigs/`. Expect FAIL.
- [ ] **Step 3: Implement** as mapped above. Results come back in entry order. `appconfig.Load(files, e.Path, deref(e.Destination))`.
- [ ] **Step 4: Run** `cd server && go test ./internal/appconfigs/ && docker build --target server .`. Expect PASS and a successful build.
- [ ] **Step 5: Commit** `feat(server): parse Kaji configs in process`

### Task 3: Sync reads Kaji configs

**Files:**
- Modify: `server/internal/sync/sync.go`, `limits.go`, `syncnow.go`, `helpers_test.go`, `sync_test.go`, `limits_test.go`, `syncnow_test.go`; `server/internal/store/queries/projects.sql` (drop `RecordParseFailure`), regenerated `server/internal/store/db/` (`cd server && go generate ./...`); `web/app/(shell)/projects/form.tsx` (default `["config/*.yml"]`, help text names `config/shop.yml` and `config/shop.staging.yml`)
- Test: `server/internal/sync/sync_test.go`

**Interfaces:**
- Consumes: Task 2's `appconfigs.Entry`, `Result`, `Parser`, `ErrorClass`.
- Produces: `sync.Parser` interface with the same method set, now over `appconfigs` types. `Syncer.Parser` type unchanged in name.

- [ ] **Step 1: Write the failing tests.** Convert every Kamal fixture in the sync tests to Kaji configs (`kaji import` on each, then fix the output by hand). Add `TestSyncKamalConfigKeepsApps`: sync a Kaji repo, then a commit that turns `config/shop.yml` back into Kamal YAML. The app, its releases and its deploys remain, and `config_errors` has one entry with class `appconfig.Error`, file `config/shop.yml` and line 1. Add `TestSyncStrayYAMLIsConfigError`: `config/shop.yml` plus `config/notes.yml` (`a: 1`) under glob `config/*.yml` gives one app and one config error for `config/notes.yml`.
- [ ] **Step 2: Run** `cd server && go test ./internal/sync/`. Expect FAIL (fixtures no longer parse with the Kamal fake, or the import is missing).
- [ ] **Step 3: Implement.** Swap `kamalconfig` for `appconfigs`. Delete `recordParseFailure`, `parseRetryPending`, `ParseRetry`, `ParseRetryMax` and `parseErrorClass`, along with their tests: a whole-parse failure can't happen any more. Keep the `parse_failed_sha` and `parse_failures` columns (no migration) but stop writing them. In `syncnow.go`, keep only the `context.Canceled` case. Comments drop "Kamal" (limits: "in Kaji's manner" → "the key, then the problem").
- [ ] **Step 4: Run** `cd server && go test -race ./... && cd ../web && pnpm typecheck`. Expect PASS.
- [ ] **Step 5: Commit** `feat(server): sync reads Kaji configs`

### Task 4: Templates in Kaji's format, and the deploy workflow

**Files:**
- Delete: `server/internal/templates/kamal/`
- Create: `server/internal/templates/kaji/app.yml`, `kaji/edge.yml`, `kaji/agent.yml`
- Modify: `server/internal/templates/templates.go` (`//go:embed github kaji dockerfiles`), `server/internal/templates/github/meridian-deploy.yml`
- Test: `server/internal/templates/templates_test.go`

**Interfaces:**
- Produces template names `kaji/app.yml`, `kaji/edge.yml` and `kaji/agent.yml`, with these variables:
  - `app.yml`: `app, description, kind, source_repo, image, registry, registry_username, port, hosts` (YAML flow list), `http_hosts` (flow list, empty when no hosts are known yet), `log_headers` (`""` or `"      log_request_headers: [Cf-Connecting-Ip, Cf-Ipcountry, Cf-Ray]\n"`), `env` (`""` or the Rails block `env:\n  secret: [SECRET_KEY_BASE]\n`). The registry password is the secret name `REGISTRY_PASSWORD`. Labels are `meridian.kind` and `meridian.source`.
  - `edge.yml`: `app, tunnel, secret, accessories` (rendered blocks). It's accessories only, with one `cloudflared-<label>` accessory per host: `image: cloudflare/cloudflared:2026.11.2`, `hosts: [<host>]`, `cmd: [tunnel, --no-autoupdate, run]`, `env: {secret: [<secret>]}`. The header comment says to start them with `kaji accessory up cloudflared-<label> -c <path>`. No anchors.
  - `agent.yml`: `meridian_url, agent_version, hosts` (flow list). `app: meridian-agent`, accessories only. `docker` is `tecnativa/docker-socket-proxy:v0.4.1` with `env.clear {CONTAINERS: "1", POST: "0"}` and `volumes [/var/run/docker.sock:/var/run/docker.sock:ro]`. `agent` is `ghcr.io/bigint/meridian-agent:<agent_version>` with `env.clear {MERIDIAN_URL, DOCKER_HOST: tcp://meridian-agent-docker:2375, MERIDIAN_LABELS: region=REGION,provider=PROVIDER, MERIDIAN_LOGS: "1"}`, `env.secret [MERIDIAN_TOKEN]`, and the three `/host/…` volumes from the old template.
  - `github/meridian-deploy.yml`: variables `branch, kaji_version`. The plan job is unchanged, except its warning says "No config for $file". The deploy job is `kaji:`. It downloads and verifies Kaji (Global Constraints) for `runner.arch`, then runs the existing secrets export step. The run step is `kaji deploy -c "$DEPLOY_CONFIG" ${DEPLOY_DESTINATION:+-d "$DEPLOY_DESTINATION"} --version "$DEPLOY_VERSION"` with `KAJI_SSH_KEY: ${{ secrets.KAJI_SSH_KEY }}`. There's no Ruby, no ssh-agent action and no `--skip-push`. Input descriptions say "Config path, e.g. config/shop.yml" and "Destination (optional)".

- [ ] **Step 1: Write the failing test.** `TestTemplatesLoad` renders each Kaji template with realistic values: app.yml with and without `http_hosts`, with the tunnel headers and the Rails env, plus its destination overlay; edge.yml with two hosts; agent.yml with two hosts. Each must pass `appconfig.Load`. `TestWorkflowRunsKaji`: the rendered workflow contains `kaji deploy`, contains no `kamal` (case-insensitive) and no `ruby`, and parses as YAML.
- [ ] **Step 2: Run** `cd server && go test ./internal/templates/`. Expect FAIL.
- [ ] **Step 3: Write the templates** as specified.
- [ ] **Step 4: Run** `cd server && go test ./internal/templates/`. Expect PASS.
- [ ] **Step 5: Commit** `feat(server): Kaji templates and a workflow that runs kaji deploy`

### Task 5: Actions, tunnels and the command line use Kaji

**Files:**
- Modify: `server/internal/actions/actions.go` (`KamalVersion` → `KajiVersion`; the accessories refusal reads "… only runs accessories: start them with kaji accessory up, not a deploy"; `ProposeWorkflow` title `ci: deploy with Kaji when a version file changes`, body names `KAJI_SSH_KEY` and `REGISTRY_PASSWORD`), `actions/newapp.go` (render `kaji/app.yml`; the destination overlay is `servers.web.hosts` plus `servers.web.http.hosts`; the check uses `appconfigs.Parser`, with message `"The generated config is invalid: " + msg`; the tunnel step routes to `http://torii:80`; the secret step names `REGISTRY_PASSWORD`), `actions/tunnels.go` (`appconfigs`; `"The change makes the config invalid: " + msg`), `server/internal/tunnels/setup.go` (render `kaji/edge.yml`; `ConfigPathFor` default glob `config/*.yml`; `BootCommand` → `BootCommands() []string`, one `kaji accessory up <name> -c <path>` per connector), `tunnels/tunnels.go` (`AccessoryCommand(config db.App, verb, name string) string` builds `kaji accessory <up|down> <name> -c <path>[ -d <dest>]`; comments say Torii), `tunnels/connectors.go` (`editAccessories` and `connectorLines` write Task 4's connector block; remove commands are `kaji accessory down <name> …` with no `-y`), `server/internal/api/agenttokens.go` (`kaji/agent.yml`, with hosts left as `[SERVER]` for the reader to fill in), `server/internal/api/{api.go,projects.go,settings.go}`, `server/api/openapi.yaml` (`kamal_version` → `kaji_version`; `connections.kamal`/`KamalConnection` → `connections.kaji`/`KajiConnection`; the traffic summary "as Torii logs them"), regenerated `server/internal/api/gen.go` and `web/lib/api/schema.d.ts`, `server/cmd/meridian/main.go` (`KajiVersion: cfg.Version`; `parse-check` → `check-config [file|-]`, which runs `appconfigs.Parser` and prints `Read <path>: app <app>, image <image>`; drop `newRunner`, the Ruby lookup and the "kamal" log field), `server/internal/config/config.go` (drop `ParseUser`/`MERIDIAN_PARSE_USER`), the web pages that read `kamal_version` and `connections.kamal`
- Test: the existing tests in `actions/`, `tunnels/` and `api/`, updated; `server/internal/api/settings_test.go`, `projects_test.go` (`KajiVersion`)

**Interfaces:**
- Consumes: Task 2's `appconfigs`, Task 4's template names and variables.
- Produces: `actions.Actions.KajiVersion string`, `api.Deps.KajiVersion string`, JSON `kaji_version`, `connections.kaji.version`, and `(*tunnels.Setup).BootCommands() []string`.

- [ ] **Step 1: Update the tests first.** Expected configs, commands and messages change to the forms above. Add `TestConnectorChangeLoads`: the content of a connector change that adds one host and drops another passes `appconfig.Load`. Add `TestNewAppTunnelRoutesToTorii`: the PR body contains `http://torii:80`.
- [ ] **Step 2: Run** `cd server && go test ./internal/actions/ ./internal/tunnels/ ./internal/api/`. Expect FAIL.
- [ ] **Step 3: Implement** the changes listed under Files. Regenerate with `cd server && go generate ./...` and `cd web && pnpm generate`, then fix the web type errors that follow.
- [ ] **Step 4: Run** `cd server && go test -race ./... && cd ../web && pnpm typecheck && pnpm test`. Expect PASS. Then `grep -rni kamal server/internal server/cmd server/api` prints nothing except `kaji import` mentions.
- [ ] **Step 5: Commit** `feat(server): New app, tunnels and the CLI write and check Kaji configs`

### Task 6: The agent knows Torii

**Files:**
- Modify: `agent/snapshot.go` (`proxyContainerName = "torii"`; type `kamalContainer` → `container`; comments cite Kaji's naming, not Kamal's source files), `agent/tailer.go` (`refusedNotKamal` → `refusedNotOurs = "not a Meridian container"`), `agent/sampler.go`, `agent/main.go` (comments), `agent/README.md`, `agent/testdata/containers.json` and `agent/testdata/inspect/*` (proxy `torii`, image `ghcr.io/bigint/meridian-torii:v0.2.0`), `server/testdata/snapshots/*.json`, `server/internal/live/{traffic.go,viewer.go}`, `server/internal/store/queries/live.sql` (comments), `server/internal/web/proxy.go` (comment)
- Test: `agent/agent_test.go`, `agent/tailer_test.go`, `agent/logs_test.go`, `agent/stats_test.go`

**Interfaces:**
- Produces: snapshot JSON unchanged; the proxy's entry has `name: "torii"` and `kind: "proxy"`.

- [ ] **Step 1: Write the failing tests.** `TestClassifyTorii`: name `torii`, no labels → `Kind == "proxy"`. `TestClassifyKamalProxyIsNotProxy`: name `kamal-proxy`, no labels → not kept. Update the fixtures.
- [ ] **Step 2: Run** `cd agent && go test ./...`. Expect FAIL.
- [ ] **Step 3: Implement** the rename and the constant.
- [ ] **Step 4: Run** `cd agent && go test -race ./... && cd ../server && go test -race ./...`. Expect PASS.
- [ ] **Step 5: Commit** `feat(agent): Torii is the proxy`

### Task 7: Ruby leaves Meridian

**Files:**
- Delete: `parser/`, `server/internal/kamalconfig/`
- Modify: `Dockerfile` (no `RUBY_VERSION`, no `parser` stage; the final stage is `docker.io/library/debian:trixie-slim` with `procps sqlite3 tini ca-certificates`; no `sudo`, no `meridian-parse` user, no sudoers file, no `LABEL service`; Node is still copied from the `web` stage), `bin/setup`, `bin/ci` (drop the two Parser steps), `.github/workflows/ci.yml` (drop the Ruby setup), `bin/dev` (comment), `.dockerignore` if it names `parser/`
- Test: none new; the image build and existing suites are the check

- [ ] **Step 1: Delete and edit** as listed.
- [ ] **Step 2: Run** `docker build -t meridian:planb .`, then `docker run --rm -d -p 127.0.0.1:3009:80 -e SECRET_KEY_BASE=$(openssl rand -hex 64) -e MERIDIAN_URL=http://localhost:3009 meridian:planb`, and `curl -fsS localhost:3009/healthz`. Expect 200. Then `docker run --rm --entrypoint sh meridian:planb -c 'command -v ruby || echo none'` prints `none`.
- [ ] **Step 3: Run** `bin/ci`. Expect every step green.
- [ ] **Step 4: Commit** `chore: remove the Ruby config parser`

### Task 8: Meridian deploys itself with Kaji

**Files:**
- Delete: `config/deploy.yml`, `.kamal/`, `docs/config/deploy.yml`, `docs/.kamal/`
- Create: `config/meridian.yml`, `docs/config/meridian-docs.yml`
- Modify: `.github/workflows/docs-deploy.yml` (comments say Kaji; `VERSION_FILE` stays as long as `bigint/infra` keeps it; see the last step), `README.md` Install paragraph

`config/meridian.yml` has `app: meridian`, `image: ghcr.io/bigint/meridian`, and a role `web` with `hosts: [meridian.internal.example.com]` (placeholder 1), `port: 80` and `http: {hosts: [meridian.example.com], tls: true, health_path: /healthz}` (placeholder 2; the old config used the default `/up`, which Meridian doesn't serve, so `/healthz`, which Task 7 checks, is the right path). It also has `env.clear {MERIDIAN_URL: https://meridian.example.com}` (placeholder 3), `env.secret [SECRET_KEY_BASE, GITHUB_APP_ID, GITHUB_APP_PRIVATE_KEY]`, `registry {server: ghcr.io, username: your-github-user, password: REGISTRY_PASSWORD}` (placeholder 4; `image` is placeholder 5) and `volumes [meridian_storage:/meridian/storage]`. Keep the old file's numbered-placeholder comments and any env keys it sets.

- [ ] **Step 1: Write the files.** Copy every env key and volume the old `config/deploy.yml` set; drop `builder` and `proxy`.
- [ ] **Step 2: Run** `cd kaji && go run ./cmd/kaji check -c ../config/meridian.yml && go run ./cmd/kaji check -c ../docs/config/meridian-docs.yml`. Expect both to report OK.
- [ ] **Step 3: Commit** `chore: Meridian and its docs deploy with Kaji`
- [ ] **Step 4: Tell the user** that `bigint/infra` (its Meridian deploy workflow and `kamal/meridian-docs.version`) needs the same move. It's another repository, so it isn't done here.

### Task 9: Lab runs Kaji

**Files:**
- Modify: the lab runner's image (`lab/runner/Dockerfile`: install the Kaji binary built from `kaji/` in place of the Kamal gem and Ruby), `bin/lab` (the `kamal` command becomes `kaji`, running `kaji` with the same mounts; `KAMAL_REGISTRY_PASSWORD` → `REGISTRY_PASSWORD`; `KAMAL_SSH_PRIVATE_KEY` → `KAJI_SSH_KEY`), `lab/README.md`, `lab/umami/` (drop the Kamal `service` label; Kaji labels containers itself), `lab/site/` comments (`/up` "for Torii")
- Test: `script/kaji-smoke.sh` (plan A's lab smoke) and `script/smoke.sh`

- [ ] **Step 1: Edit** as listed. The README's flow diagram reads "runner: Actions runner with Kaji" and "kaji deploy over SSH". The accessories section uses `bin/lab kaji owner/infra-repo accessory up db -c deploy/umami.yml`.
- [ ] **Step 2: Run** `bin/lab up && script/kaji-smoke.sh`. Expect PASS (deploy, switch, nothing dropped).
- [ ] **Step 3: Commit** `chore(lab): the runner deploys with Kaji`
- [ ] **Step 4: Tell the user** that `bigint/meridian-infra-test` needs its configs converted with `kaji import`. It's another repository.

### Task 10: Words: web copy, docs, README, contributing

**Files:**
- Modify: every file under `web/app`, `web/components` and `web/lib` that says Kamal (63 mentions in 27 files; `web/lib/logs/structured.ts` parses Torii's lines, which have the same shape), `web/e2e` expectations that quote copy, `docs/**` (38 files; `docs/docs.json` navigation), `README.md` (tagline "an open-source control room for deploys: Kaji deploys, Torii routes, Git records everything"; principle 2 becomes "**One deploy path.** Meridian commits; CI runs `kaji deploy`. Deploy status comes from CI."), `CHANGELOG.md` (an Unreleased entry: Kamal configs are no longer read, run `kaji import`, the secrets are renamed, Ruby has left the image), `contributing/architecture.md`, `contributing/development.md`, `contributing/decisions.md` (a new entry superseding 1, 2, 3 and 48: configs are parsed in process because the format has no ERB; old entries stay as history)
- Create: `docs/guides/move-from-kamal.mdx` (per config, `kaji import config/deploy.yml -o config/<app>.yml`, then fix the warnings, rename secrets, replace the workflow from Meridian's Settings, stop `kamal-proxy` and let the first `kaji deploy` boot Torii). This is the one doc that names Kamal throughout.
- Test: `cd web && pnpm test && pnpm e2e`; `bin/docs check`

- [ ] **Step 1: Edit** the copy. Keep sentences short and plain, as the existing copy does. Commands shown to users are the Kaji forms from Tasks 4 and 5.
- [ ] **Step 2: Run** `git grep -il kamal -- ':!CHANGELOG.md' ':!contributing/decisions.md' ':!contributing/specs' ':!docs/guides/move-from-kamal.mdx' ':!kaji/'`. Expect no output.
- [ ] **Step 3: Run** `cd web && pnpm typecheck && pnpm lint && pnpm test && pnpm e2e`, then `bin/docs check`. Expect PASS.
- [ ] **Step 4: Commit** `docs: Meridian runs on Kaji and Torii`
