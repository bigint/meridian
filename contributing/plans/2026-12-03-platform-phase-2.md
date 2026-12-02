# Platform phase 2 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A push to an app's source repo builds on one build server, Kamal-style over SSH, and goes live on every node. Each node also runs a `cloudflared` connector, so Cloudflare can send any request to any node.

**Architecture:**
- **Builds:** for apps with Build on push, Meridian polls each source repo's head. A new commit queues a build. An in-process runner downloads the commit's tarball from GitHub, strips the top directory, and posts it to the build server's Docker `/build` over SSH. It pushes the image to the registry the config names. For each destination with Deploy on push, it commits the tag to the version file, and phase 1 deploys from there.
- **Fleet:** `hosts: ["*"]` means every server whose role is `node`. Sync expands it into assignments, so a role change re-syncs.

**Tech Stack:** Go (kaji, server), SQLite via sqlc, oapi-codegen, Next.js (web), Docker-in-Docker lab.

**Spec:** `contributing/specs/2026-12-03-platform-phase-2-design.md`

## Global Constraints

- **`ci` projects behave exactly as today.** Builds, `"*"` expansion and connector handling apply only to `deploy_mode = 'nodes'`. `"*"` in a `ci` project is a config error: `hosts: ["*"] works only in a project deploying with Meridian's servers`.
- **No new modules in `kaji/` or `server/`.** SSH comes from `golang.org/x/crypto/ssh`, which is already in `kaji/go.mod`. Key generation uses `crypto/ed25519` with `ssh.NewPublicKey`/`ssh.MarshalAuthorizedKey`.
- **Secret values stay private.** The build server's private key and registry passwords are never logged, never returned by the API, and never in a build log or an event.
- **No GitHub tokens on the build server.** It receives only the tar context.
- **One migration for this phase:** `server/internal/store/migrations/0003_builds.sql`.
- **A build log keeps its last 1 MiB:** `MaxBuildLogBytes = 1 << 20`.
- **Builds on one build server run one at a time.**
- **Pushed images are tagged with the commit's 7-character short SHA.**
- **The version-file commit from a build uses the same `commitMessage`, `[skip ci]` included.** It is recorded as kind `deploy` with no actor, and Activity shows it "by Meridian".
- **Checks:** `bin/ci` passes at the end of every task that touches code. `e2e/projects.spec.ts:77` is known to fail on main and is excluded.

## Review Focus

1. **The build server is unreachable or SSH fails mid-build.** The build ends `failed` with the reason. Meridian keeps serving and nothing is committed. Queued builds wait for the next try.
   - Test: `TestRunnerBuildServerDownFailsBuild` (Task 7).
2. **The build server's host key changes.** No build runs and nothing is pushed, until the operator accepts the new key.
   - Test: `TestRunnerRefusesChangedHostKey` (Task 7).
3. **The operator rolls back, then someone pushes.** The push builds but does not deploy, because Roll back turned Deploy on push off.
   - Test: `TestRollBackTurnsOffDeployOnPush` (Task 8).
4. **A node loses the `node` role.** It removes its `cloudflared` connector before any app container, so Cloudflare stops sending it traffic first.
   - Test: `TestPassRemovesConnectorFirst` (Task 3).
5. **GitHub's tarball wraps the repo in `owner-repo-sha/`.** The build context has the repo's files at its root, so `Dockerfile` and `COPY . .` work.
   - Test: `TestStripTopDir` (Task 7).

---

### Task 1: `hosts: ["*"]` in Kaji's config

**Files:**
- Modify:
  - `kaji/appconfig/config.go`: `Role.RunsOn`, `Accessory.RunsOn`
  - `kaji/appconfig/validate.go`: the accessory `"*"` rule
  - `kaji/appconfig/hostsecrets.go`: match hosts with `RunsOn`
  - `kaji/internal/deploy/plan.go` and `run.go`: role filters use `RunsOn`
  - `kaji/internal/deploy/run.go`: `Run` refuses `"*"`
  - `kaji/internal/node/node.go`: the accessory loop uses `RunsOn`
- Test: `kaji/appconfig/validate_test.go`, `kaji/appconfig/hostsecrets_test.go`, `kaji/internal/deploy/run_test.go`

**Interfaces:**
- Produces:
  - `const appconfig.AllNodes = "*"`
  - `func (r Role) RunsOn(host string) bool`: true when `host` is listed or `"*"` is.
  - `func (a Accessory) RunsOn(host string) bool`: the same.
  - Every per-host match in `appconfig` and `deploy` goes through these two methods.

- [ ] **Step 1: Write the failing tests**
  - `TestRoleRunsOnStar`
  - `TestAccessoryStarOnlyForCloudflared`: `hosts: ["*"]` with image `cloudflare/cloudflared:2026.11.0` passes. With `postgres:17`, it fails with `accessory "db" can't run on every node ("*"); name its hosts`.
  - `TestHostSecretsStarRole`: a `"*"` role's secrets are returned for any host.
  - `TestRunRefusesStar`: `deploy.Run` on a config with `"*"` fails with `hosts: ["*"] is for kaji node; Meridian expands it`.
  - `TestRunHostStarRole`: `RunHost(cfg, "n1", …)` deploys a `"*"` role.
- [ ] **Step 2: Run and see them fail:** `cd kaji && go test ./appconfig ./internal/deploy`
- [ ] **Step 3: Implement.** The cloudflared rule matches the image repository `cloudflare/cloudflared`, with any tag.
- [ ] **Step 4: Run** `cd kaji && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(kaji): hosts: ["*"] means every node`

---

### Task 2: Kaji's SSH and Docker client become shared packages, with build, push and pinned host keys

**Files:**
- Move:
  - `kaji/internal/remote` → `kaji/remote`
  - `kaji/internal/docker` → `kaji/docker`
  - Update every import with `git mv` and `gofmt`.
- Modify:
  - `kaji/remote/ssh.go`: a pinned host-key option
  - `kaji/docker/client.go`: `Build`, `Push`
- Test: `kaji/remote/ssh_test.go`, `kaji/docker/client_test.go`

**Interfaces:**
- Produces:
  - `type remote.HostKeyPin struct{ Key string; OnFirst func(key string) error }`
    - `Key` is an `ssh.MarshalAuthorizedKey` line. When set, a different key fails with `remote.ErrHostKeyChanged`.
    - When `Key` is empty, the presented key is handed to `OnFirst` and trusted.
  - `Auth` gains `Pin *HostKeyPin`. A set `Pin` replaces `known_hosts` checking.
  - `var remote.ErrHostKeyChanged = errors.New("the server's SSH host key changed")`
  - `func (c *docker.Client) Build(ctx context.Context, tag string, context io.Reader, log io.Writer) error`
    - Sends `POST /build?t=<tag>&rm=1&forcerm=1` with `Content-Type: application/x-tar`.
    - Decodes the JSON progress stream: `stream` lines go to `log`, and an `error`/`errorDetail` line returns that error.
  - `func (c *docker.Client) Push(ctx context.Context, ref string, a *RegistryAuth, log io.Writer) error`
    - Sends `POST /images/{name}/push?tag=<tag>` with `X-Registry-Auth`, encoded as `Pull` already encodes it, and the same stream handling.

- [ ] **Step 1: Write the failing tests**
  - `TestPinRefusesChangedKey`
  - `TestPinCallsOnFirst`
  - `TestBuildStreamsLogAndFailsOnErrorLine`: a fake Docker answering `{"stream":"Step 1/2"}` then `{"error":"boom"}` gives a log containing `Step 1/2` and the error `boom`.
  - `TestPushSendsRegistryAuth`
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd kaji && go test -race ./... && cd ../server && go build ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `refactor(kaji): remote and docker are shared packages; docker builds and pushes`

---

### Task 3: Connector units start last and stop first

**Files:**
- Modify:
  - `kaji/nodeapi/nodeapi.go`: `Unit.Connector`
  - `kaji/internal/node/node.go`: apply order, connector removal
  - `kaji/internal/node/state.go`: remember `Connector` and the accessory names
- Test: `kaji/internal/node/node_test.go`, `kaji/nodeapi/nodeapi_test.go`

**Interfaces:**
- Produces:
  - `nodeapi.Unit.Connector bool` (JSON `connector,omitempty`): the unit runs only `cloudflare/cloudflared` accessories. It is part of `Fingerprint`.
- The node's behaviour changes:
  - **Applying:** within a pass, it applies non-connector units first, in key order. It applies connector units only when every non-connector unit in `Units` is succeeded, at its fingerprint.
  - **Removing:** connector keys in `Remove` go before any other key. Removing a connector unit calls `deploy.AccessoryDown` for each accessory it ran, as a one-host config. This is the only accessory a node removes.

- [ ] **Step 1: Write the failing tests**
  - `TestPassAppliesConnectorLast`: with units `edge` (connector) and `web`, the calls show `web` created before `cloudflared`.
  - `TestPassHoldsConnectorWhileAppFails`: with `web` failing, the connector isn't started, and it starts on the pass after `web` succeeds.
  - `TestPassRemovesConnectorFirst`: with `Remove: ["edge", "web"]`, the connector's Stop/Remove come before `web`'s.
  - `TestConnectorInFingerprint`
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd kaji && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(kaji): a node starts its tunnel connector last and removes it first`

---

### Task 4: Server roles, the build server's SSH settings, and Meridian's build key

**Files:**
- Create:
  - `server/internal/store/migrations/0003_builds.sql`
  - `server/internal/store/queries/builds.sql`
  - `server/internal/buildkey/buildkey.go`
- Modify:
  - `server/internal/vault/vault.go`: `SealGlobal`, `OpenGlobal`
  - `server/internal/api/servers.go`
  - `server/api/openapi.yaml` (regenerate)
- Test:
  - `server/internal/store/migrate_test.go`
  - `server/internal/vault/vault_test.go`
  - `server/internal/buildkey/buildkey_test.go`
  - `server/internal/api/servers_test.go`

**Interfaces:**
- **Schema in `0003_builds.sql`:**
  - `servers` gains:
    - `role TEXT NOT NULL DEFAULT '' CHECK (role IN ('', 'node', 'build'))`
    - `ssh_address TEXT`, `ssh_user TEXT`, `ssh_port INTEGER`, `ssh_host_key TEXT`
  - `apps` gains `build_on_push BOOLEAN NOT NULL DEFAULT 0` and `deploy_on_push BOOLEAN NOT NULL DEFAULT 0`.
  - New table `global_secrets(name TEXT PRIMARY KEY, nonce BLOB NOT NULL, ciphertext BLOB NOT NULL, updated_at)`.
  - New table `builds`:
    - `id`, `project_id` (references projects, `ON DELETE CASCADE`), `source_repo`, `commit_sha`, `image` (repository without tag), `tag`
    - `status CHECK (status IN ('queued','building','pushed','failed','cancelled'))`
    - `error`, `log TEXT NOT NULL DEFAULT ''`, `created_at`, `started_at`, `finished_at`
    - `UNIQUE(image, commit_sha)`
    - an index on `(status, created_at)`
- **Vault:** `func (v *Vault) SealGlobal(name, value string) (nonce, ct []byte, err error)` and `OpenGlobal`. Their AAD is `global/<name>`, so they can never open a project's value.
- **Build key:** `buildkey.Get(ctx, st *store.Store, v *vault.Vault) (publicKey string, signer ssh.Signer, err error)`.
  - On first use it generates an ed25519 key and seals it as global secret `build_ssh_key`.
  - With a nil vault it returns `ErrNoVault`.
- **API:**
  - `PUT /api/servers/{id}/role` with body `{role, ssh_address?, ssh_user?, ssh_port?}`:
    - Answers 422 with field errors when `role = build` and there is no `ssh_address`.
    - Only one server may hold `build`: field error `role: "another server already builds: <name>"`.
    - A change of role to or from `node` calls `scheduler.SyncLater` for every nodes project.
    - Records event `server.role`.
  - `POST /api/servers/{id}/host-key/accept`: clears `ssh_host_key`, so the next build pins the new key. Records event `server.host_key_accepted`.
  - `GET /api/build-key`: returns `{public_key}`, or 422 with `noSecretsKey`.
  - `ServerDetail` gains `role`, `ssh_address`, `ssh_user`, `ssh_port`, `ssh_host_key_pinned bool`.

- [ ] **Step 1: Write the failing tests**
  - `TestMigrate0003`
  - `TestSealGlobalNotOpenableAsProject`
  - `TestBuildKeyStableAcrossCalls`
  - `TestSetRoleBuildNeedsAddress`
  - `TestOnlyOneBuildServer`
  - `TestNodeRoleChangeSyncsNodesProjects`
  - `TestBuildKeyNeverReturnsPrivate`: the response body has no `PRIVATE KEY`.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement**, then `cd server && go generate ./...`.
- [ ] **Step 4: Run** `cd server && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): server roles, the build server's SSH settings and Meridian's build key`

---

### Task 5: Sync and desired state expand `"*"`

**Files:**
- Modify:
  - `server/internal/sync/sync.go` (`recordAssignments`, the config error for `ci`)
  - `server/internal/sync/servers.go` (`gitHosts` skips `"*"`)
  - `server/internal/desired/desired.go` (`hostFor`, `hasRoleOn`, `Unit.Connector`)
  - the query `ListNodeServers`
- Test: `server/internal/sync/sync_test.go`, `server/internal/desired/desired_test.go`

**Interfaces:**
- **Sync, nodes projects:** a role host `"*"` becomes one assignment per server with `role = 'node'`. It never creates a server row named `*`. The assignment set is replaced on every sync, so a node losing its role loses its assignments, and phase 1's removal takes it from there.
- **Sync, `ci` projects:** the same config is a config error with the exact text from Global Constraints.
- **Desired state:** `hostFor` treats `"*"` as matching a server with role `node`. It returns `server.Name` as `Unit.Host`.
  - A `cloudflare/cloudflared` accessory with `"*"` makes a unit on every node.
  - An accessories-only unit whose accessories are all cloudflared has `Connector: true`.

- [ ] **Step 1: Write the failing tests**
  - `TestStarAssignsEveryNode`: two `node` servers and one with no role give two assignments.
  - `TestStarIsConfigErrorInCI`
  - `TestStarNeverCreatesServerRow`
  - `TestNodeRoleRemovedDropsAssignments`
  - `TestDesiredStarRoleUnit`
  - `TestDesiredConnectorUnitOnEveryNode`
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd server && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): hosts: ["*"] runs an app on every node`

---

### Task 6: GitHub: a repo's default branch and a commit's tarball

**Files:**
- Modify:
  - `server/internal/githost/githost.go` (the `Host` interface)
  - `server/internal/githost/github.go`
  - `server/internal/githost/githubtest` (the fake)
- Test: `server/internal/githost/github_test.go`

**Interfaces:**
- **Produces:**
  - `DefaultBranch(ctx context.Context, repo Repo) (string, error)`
  - `Tarball(ctx context.Context, repo Repo, sha string) (io.ReadCloser, error)`: a gzip tar from `GET repos/{o}/{n}/tarball/{sha}`, with the installation's credentials. It follows the redirect with the same client.
- **The fake** serves both from in-memory files, wrapped in `owner-repo-<sha7>/` as GitHub does.
- **Errors:** a 404 or 403 is `githost.ErrNotFound`. Task 7 shows it as "Meridian can't read <repo> through this project's GitHub App installation."

- [ ] **Step 1: Write the failing tests** `TestTarballFollowsRedirect` and `TestDefaultBranch`.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd server && go test ./internal/githost`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): read a repo's default branch and a commit's tarball`

---

### Task 7: The build runner

**Files:**
- Create:
  - `server/internal/builds/poll.go`
  - `server/internal/builds/runner.go`
  - `server/internal/builds/tar.go`
- Modify:
  - `server/internal/sync/syncnow.go`: call `builds.Poll` after `Sync` for nodes projects
  - `server/cmd/meridian/main.go`: start the runner like `snapshots.Run`, with a context and a done channel
- Test:
  - `server/internal/builds/poll_test.go`
  - `server/internal/builds/runner_test.go`
  - `server/internal/builds/tar_test.go`

**Interfaces:**
- Consumes:
  - `githost.DefaultBranch` and `Tarball` (Task 6)
  - `buildkey.Get` (Task 4)
  - `remote.Dial` with `Pin` (Task 2)
  - `docker.Build`/`Push` (Task 2)
  - `actions.DeployBuilt` (Task 8), through an interface, so this task doesn't wait on Task 8
- Produces:
  - `type Deployer interface{ DeployBuilt(ctx context.Context, appID int64, tag string) (actions.Done, error) }`. The tests use a fake, and Task 8's `*actions.Actions` satisfies it.
  - `func Poll(ctx context.Context, st *store.Store, git githost.Host, projectID int64, now time.Time) error`
    - For each app of the project with `build_on_push` and a source repo, it reads the head of the default branch.
    - If no build exists for `(image, sha)`, it inserts one as `queued` and marks older `queued` builds of that image `cancelled`, with error `superseded by <sha7>`.
    - `image` is the config's image without a tag.
  - `type Runner struct{ Store; Git; Vault; Deploy Deployer; Dial func(ctx, addr string, port int, user string, signer ssh.Signer, pin *remote.HostKeyPin) (*docker.Client, func(), error); Log *slog.Logger; Now func() time.Time }`
  - `func (r *Runner) Run(ctx context.Context)` picks the oldest `queued` build every 5 s, one at a time. At startup it marks builds left `building` as `queued` again.
  - `func (r *Runner) Cancel(buildID int64) error` cancels the running build's context. The build ends `cancelled`.
  - `func StripTopDir(gz io.Reader, w io.Writer) error` re-tars GitHub's tarball without its first path element, keeping modes, symlinks and directories.
  - `const MaxBuildLogBytes = 1 << 20`
- **One build:**
  1. Resolve the `build` server.
  2. Dial with the pinned key, saving the key on first use.
  3. Stream the tarball through `StripTopDir` into `Build(tag = image + ":" + sha7)`.
  4. `Push` with the registry credentials. The password comes from the project's vault value named by `registry.password`.
  5. Mark the build `pushed`.
  6. For every app row of the project with this source repo and image and `deploy_on_push`, call `actions.DeployBuilt(ctx, appID, sha7)`.
- **Logging:** the log keeps the last `MaxBuildLogBytes`. A failure sets `status = failed` and `error` to the first line of the cause. With no build server, the error is "No server builds images. Give one the build role on its page."

- [ ] **Step 1: Write the failing tests**
  - `TestPollQueuesNewHead`
  - `TestPollSupersedesQueued`
  - `TestPollSkipsAppsWithoutBuildOnPush`
  - `TestPollUnreadableRepo`: it records nothing, and the app's problem text names the repo.
  - `TestStripTopDir`
  - `TestRunnerBuildsPushesAndDeploys`: with a fake Docker and a fake actions, the build is `pushed` and `DeployBuilt` is called once per Deploy-on-push destination, and only those.
  - `TestRunnerBuildServerDownFailsBuild`
  - `TestRunnerRefusesChangedHostKey`
  - `TestRunnerCancel`
  - `TestRunnerLogKeepsTail`
  - `TestRunnerRequeuesBuildingAtStart`
  - `TestRunnerNeverLogsRegistryPassword`
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement.** The runner dials through `remote.Dial` and `docker.New(host.DialDocker)`, so the tests swap in a fake `Dial`.
- [ ] **Step 4: Run** `cd server && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): build on one build server over SSH, push, and deploy on push`

---

### Task 8: Actions, switches and the API for builds

**Files:**
- Modify:
  - `server/internal/actions/actions.go`: `DeployBuilt`, and RollBack clears `deploy_on_push`
  - `server/internal/api/apps.go`
  - `server/api/openapi.yaml` (regenerate)
  - `server/internal/actions/newapp.go`: new apps in nodes projects that have a source repo start with both switches on
- Test: `server/internal/actions/actions_test.go`, `server/internal/api/apps_test.go`

**Interfaces:**
- Produces:
  - `func (a *Actions) DeployBuilt(ctx context.Context, appID int64, tag string) (Done, error)`
    - Behaves as `Deploy`, with no actor. It records kind `deploy` and event `app.deploy` with `by: "Meridian"`.
    - A tag already in the version file is a no-op returning `Done{}` with no error.
  - **RollBack on a nodes project:** sets `deploy_on_push = 0` in the same transaction and adds `"deploy_on_push": false` to the event details.
  - **`PUT /api/apps/{id}/build-settings`** with body `{build_on_push?, deploy_on_push?}`:
    - `build_on_push` is set on every app row of the same project and config path, since destinations share a source.
    - `deploy_on_push` is set on this row.
    - It records event `app.build_settings`.
    - On a `ci` project it answers 422: `Builds work only in a project deploying with Meridian's servers.`
  - **`POST /api/builds/{id}/cancel`.**
  - **`AppDetail` gains:**
    - `build_on_push`, `deploy_on_push`
    - `builds`: the newest 20 for this app's image, each `{id, commit_sha, tag, status, error, created_at, started_at, finished_at}`
    - `GET /api/builds/{id}/log` returns `text/plain`.

- [ ] **Step 1: Write the failing tests**
  - `TestDeployBuiltCommitsWithoutActor`
  - `TestDeployBuiltSameTagIsNoop`
  - `TestRollBackTurnsOffDeployOnPush`
  - `TestBuildSettingsSharedAcrossDestinations`
  - `TestBuildSettingsRefusedInCI`
  - `TestAppDetailBuilds`
  - `TestNewImageBuiltAppStartsWithSwitchesOn`
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement**, then `go generate ./...`.
- [ ] **Step 4: Run** `cd server && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): build and deploy on push switches; roll back pauses deploy on push`

---

### Task 9: Tunnels for nodes projects: one connector on every node

**Files:**
- Modify:
  - `server/internal/tunnels/setup.go` (`EdgeConfig`)
  - `server/internal/tunnels/tunnels.go` (`Coverage` for nodes projects)
  - `server/internal/templates/kaji/edge.yml`
  - `server/internal/api/tunnels.go`
  - `web/app/(shell)/tunnels/setup/page.tsx`
  - `web/app/(shell)/tunnels/page.tsx`
- Test: `server/internal/tunnels/setup_test.go`, `server/internal/tunnels/tunnels_test.go`

**Interfaces:**
- **Setup for a nodes project:** `EdgeConfig` writes one accessory, `cloudflared`, with `hosts: ["*"]`. It has no per-server entries and no `kaji accessory up` commands. The setup page's last step reads: "Every node starts its connector once its apps are running."
- **Coverage for a nodes project:** every app counts as covered. The page says "Every node runs every app and a connector."
- **Existing `edge.yml` files** in nodes projects are left as they are. The Tunnels page shows "Commit the new connector config" with the proposed file, using the existing ProposeConnectors flow.
- **`ci` projects** are unchanged byte for byte. Existing tests must pass untouched.

- [ ] **Step 1: Write the failing tests** `TestEdgeConfigNodesStar`, `TestCoverageNodesAllCovered`, `TestEdgeConfigCIUnchanged`.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement** the server side, then the web side.
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: a nodes project's tunnel runs one connector on every node`

---

### Task 10: The web app: server roles, the build key, builds and switches

**Files:**
- Modify:
  - `web/app/(shell)/servers/[id]/page.tsx`, plus a new `role-form.tsx`
  - `web/app/(shell)/apps/[id]/page.tsx`, plus a new `builds.tsx`
  - `web/app/(shell)/apps/[id]/deploy-panel.tsx`
  - `web/lib/nodes.ts`
- Test: `web/lib/nodes.test.ts`, `web/e2e/` only if a server-page spec exists

**Interfaces:**
- **Server page:**
  - A "Role" field with the options "Runs apps (node)", "Builds images (build)" and "None".
  - For `build`, it shows "SSH address", "User" (default `root`) and "Port" (default `22`).
  - It shows Meridian's public key in a copyable block, with the line: "Add this to the build server's `~/.ssh/authorized_keys`."
  - When the pinned host key changed, it shows an alert with an "Accept the new host key" button.
- **App page, nodes projects:** a "Builds" section.
  - Switches labelled "Build on push" and "Deploy on push".
  - When Roll back turned Deploy on push off, a note reads "Paused by a roll back".
  - The builds table shows commit (linked), status, duration and a "Log" link. A running build has a "Cancel" button.
- **Status words:**
  - queued → "Queued"
  - building → "Building"
  - pushed → "Built"
  - failed → "Failed", with the error
  - cancelled → "Cancelled"
- **Deploy panel:** the version list adds pushed builds' tags first.

- [ ] **Step 1: Write the failing tests:** `buildStatusWord` and `roleLabel` in `web/lib/nodes.test.ts`.
- [ ] **Step 2: Run and see them fail.**
- [ ] **Step 3: Implement**, matching the existing components (`TitledSection`, `Rows`, `Badge`, `TimeAgo`, `ConfirmButton`).
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): server roles, Meridian's build key, builds and deploy-on-push switches`

---

### Task 11: The lab builds, end to end

**Files:**
- Modify: `bin/lab` (a `build-server` subcommand), `lab/README.md`
- Create: `script/lab-build-e2e.sh`

**Interfaces:**
- **`bin/lab build-server`:** gives `aps2-az1-node-02` the `build` role through Meridian's API, with `ssh_address` set to its lab address and user `root`. It installs Meridian's public key from `GET /api/build-key` into that server's `authorized_keys`. It gives every other lab server the `node` role.
- **`script/lab-build-e2e.sh`:**
  - Setup:
    - Switches the Lab project to `nodes`.
    - Commits `lab/kaji/hello/Dockerfile` and its files to the root of the test repo, `bigint/meridian-infra-test`.
    - Commits a `hello.yml` with `meridian.source: bigint/meridian-infra-test`, `hosts: ["*"]` and the lab registry `registry:5000`.
    - Turns both switches on.
  - Checks:
    - The head commit's build reaches `pushed`.
    - Every node reports `succeeded` at that tag.
    - Every node answers 200 for `Host: hello.lab`.
  - It then rolls back and pushes a change. That build is `pushed` and nothing redeploys.
  - It prints `build e2e: ok`. `KEEP=1` leaves everything running, as `lab-nodes-e2e.sh` does.

- [ ] **Step 1: Run the script before the change.** Expected: FAIL at "bin/lab build-server: unknown command".
- [ ] **Step 2: Implement.**
- [ ] **Step 3: Run** `bin/lab agents && bin/lab nodes && bin/lab build-server && script/lab-build-e2e.sh`. Expected: `build e2e: ok`.
- [ ] **Step 4: Commit** `chore(lab): a build server and an end-to-end build check`

---

### Task 12: Docs and decisions

**Files:**
- Modify:
  - `contributing/decisions.md`: decisions 67–71
    - 67: servers have roles
    - 68: builds run over SSH on one build server
    - 69: build and deploy on push, with roll back pausing it
    - 70: `"*"` means every node
    - 71: the tunnel connector starts last and stops first
  - `contributing/architecture.md` (a "Builds" section)
  - `docs/guides/deploy-with-nodes.mdx`
  - `docs/guides/cloudflare-tunnel.mdx` (the nodes-project path)
  - `README.md` ("How it works")
- Create: `docs/guides/builds.mdx`, added to `docs/docs.json` under Ship

- [ ] **Step 1: Write the pages.** The builds guide covers:
  - giving a server the build role and installing Meridian's key
  - the two switches
  - what Roll back does
  - the limits from the spec's Known limits
- [ ] **Step 2: Run** `bin/docs check`. Expected: no broken links.
- [ ] **Step 3: Commit** `docs: builds on one build server, and every app on every node`

---

## Order and parallelism

- **Kaji chain:** Tasks 1 → 2 → 3.
- **Server chain:** Tasks 4 → 5 → 6 → 7 → 8. Task 5 needs Task 1, and Task 7 needs Tasks 2 and 6.
- **Then:** Tasks 9 and 10 need Task 8. Task 11 needs everything, and Task 12 goes last.
