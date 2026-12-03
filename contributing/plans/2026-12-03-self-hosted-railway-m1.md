# Self-hosted Railway, milestone 1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** On fresh servers, one installer command per server gives a control plane, a builder and nodes joined by a WireGuard mesh. In the UI, a team connects a GitHub repo, which builds with a Dockerfile or Railpack and goes live on a generated domain, with variables, logs, staged changes and rollback.

> Reversed: Meridian is for one person, not a team (decision 78).

**Architecture:**
- **The database is the record.** Projects hold services, and a service's settings are one JSON document with a staged draft beside it. A deployment snapshots the image, the settings and the sealed variables.
- **Every server runs `meridian-agent` and `kaji node`.** `kaji node` keeps the server on the mesh and reconciles units. The builder also runs `kaji build`, `buildkitd` and a registry.
- **Everything polls the control plane over HTTPS,** with its certificate pinned when it is self-signed.
- **`kaji node` reuses Kaji's deploy engine.** It turns each structured unit into an in-memory `appconfig.Config` and calls `deploy.RunHost`, so the Torii health switch, locks and pruning carry over unchanged.

**Tech Stack:** Go (server, kaji, torii, agent), SQLite with sqlc, oapi-codegen, Next.js, BuildKit (`buildctl`), Railpack, `distribution/registry`, WireGuard (`wgctrl`, `wireguard-go`), POSIX sh for the installer.

**Spec:** `contributing/specs/2026-12-03-self-hosted-railway-design.md` (milestone 1)

## Global Constraints

- **Fresh install only.** Migrations `0001`–`0003` are replaced by a new `0001_schema.sql`. There is no upgrade path from v0.x.
- **The mesh:**
  - Server addresses come from `10.210.0.0/16`: server index `n` gets `10.210.<n/256>.<n%256>`, and `n` starts at 1.
  - A node's container subnet is `10.211.<k>.0/24`. `k` counts from 1 among nodes, up to 254.
  - WireGuard listens on UDP `51820`.
- **The registry** is `<builder mesh address>:5000`, plain HTTP. Nodes' Docker trusts `10.210.0.0/16` as insecure registries.
- **Image refs** are `<registry>/<project id>-<service id>:d<deployment id>`.
- **Unit keys** are `svc-<service id>-<replica>`. Replica is always `0` in this milestone. The Torii service name and Kaji app name is `svc-<service id>`.
- **Service defaults:** `PORT=8080`, restart `on-failure` with 10 retries, auto-deploy on.
- **Meridian sets these on every service:** `PORT`, `MERIDIAN_SERVICE_NAME`, `MERIDIAN_PROJECT_NAME`, `MERIDIAN_PUBLIC_DOMAIN`.
- **The generated domain** is `<service>-<project>-<4 hex>.<node public IP with dashes>.sslip.io`, served by Torii with automatic TLS on the node the service runs on.
- **Logs:**
  - A build log keeps its last 1 MiB (`MaxBuildLogBytes = 1 << 20`).
  - A report error is at most 4 KiB.
- **Tokens:**
  - Join tokens are single-use and expire after 1 hour.
  - Invites expire after 7 days. *(Reversed: Meridian is for one person, decision 78. There are no invites.)*
- **Secret values stay private.** Variable values, tokens, the GitHub App key and webhook secret are never logged, put in events or written to build logs. Variables are shown only through `GET /api/services/{id}/variables`, to a signed-in user.
- **One build at a time per builder.** A queued build of a service is replaced by a newer commit's.
- **`[skip ci]` in a head commit's message skips its build.**
- **Checks:** `bin/ci` passes at the end of every task that touches code. Tests are lean: the tests this plan names, and existing suites kept green or deleted along with the code they test.

## Review Focus

1. **The control plane has no domain.** Its Torii serves a self-signed certificate. Every join line carries the SHA-256 pin of that certificate's public key, and `curl`, `meridian-agent`, `kaji node` and `kaji build` refuse any other certificate.
   - Test: `TestPinnedClientRefusesOtherCert` (Task 5).
2. **A build fails or is cancelled mid-way.** The deployment ends `failed` or `cancelled` with its log, nothing reaches a node, and the previous deployment keeps serving.
   - Tests: `TestFinishWithErrorKeepsActive` (Task 9) and `TestBuildCancelStopsBuildctl` (Task 10).
3. **A repo has no Dockerfile in the root directory, or the root directory doesn't exist.** The first builds with Railpack. The second fails the build with `root directory "<dir>" isn't in the repository`.
   - Test: `TestPlanBuilder` (Task 10).
4. **Someone rolls back, then pushes.** The push builds nothing, because rollback turned auto-deploy off. The service page says so.
   - Test: `TestRollbackPausesAutoDeploy` (Task 8).
5. **The node running a service is deleted from Settings.** The service is placed on another node at its next deploy, and the old node is sent `remove` for its unit.
   - Test: `TestPlacementSkipsDeletedNode` (Task 11).

---

### Task 1: Fresh schema; the Git-driven model removed

**Files:**
- Delete:
  - `server/internal/{sync,appconfigs,actions,tunnels,builds,buildkey,desired,templates}`
  - `server/internal/store/migrations/000{1,2,3}_*.sql`
  - `server/internal/store/v01_synced_test.go`
  - `server/internal/store/queries/{apps,assignments,releases,deploys,secret_names,secret_values,builds}.sql`
  - `server/cmd/fake-github` (Task 7 brings back a smaller fake)
  - `kaji/remote`, `kaji/internal/kamalimport`
  - The SSH paths of `kaji deploy` in `kaji/cmd/kaji/main.go`
  - Web: `apps`, `builds`, `tunnels`, `secrets` and `projects/new` under `web/app/(shell)`
  - Docs: `docs/reference/{ci-workflow,infra-repository}.mdx`, `docs/guides/{deploy,deploy-with-nodes,new-app,move-from-kamal,cloudflare-tunnel,secrets}.mdx`, and their `docs.json` entries
- Create:
  - `server/internal/store/migrations/0001_schema.sql`
  - `server/internal/store/queries/{projects,services,variables,deployments,join_tokens,invites}.sql` (projects is rewritten) *(Reversed: no `invites`, decision 78.)*
- Modify:
  - `server/internal/store/queries/servers.sql`
  - `server/internal/api/*`: drop the handlers of removed endpoints
  - `server/api/openapi.yaml`
  - `server/internal/fleet/board.go`: the board shows services × servers
  - `server/internal/scheduler`: no sync loop
- Test: `server/internal/store/migrate_test.go` (rewritten)

**Interfaces:**
- Produces these tables:
  - `users`, `sessions`, `accounts`, `events`, `placements`, `agent_tokens`, `global_secrets`, `unit_reports`: as today. `unit_reports` drops `project_id` and `version` and gains `deployment_id integer`.
  - `servers`: today's columns, with `role`/`ssh_*` replaced by:
    - `roles json NOT NULL DEFAULT '[]'` (subset of `["control","builder","node"]`)
    - `public_ip varchar`
    - `mesh_index integer UNIQUE`
    - `node_index integer UNIQUE`
    - `wg_public_key varchar`
    - `deleted_at datetime(6)`
  - `projects(id, name UNIQUE, created_at, updated_at)`
  - `services(id, project_id FK cascade, name, settings json NOT NULL, draft json, server_id FK servers NULL, domain varchar, auto_deploy_paused_at datetime(6), variables_changed_at datetime(6), last_head varchar, created_at, updated_at, UNIQUE(project_id,name))`
  - `variables(id, service_id FK cascade, name, nonce blob, ciphertext blob, updated_at, UNIQUE(service_id,name))`
  - `deployments`:
    - `id, service_id FK cascade, actor_id FK users NULL, kind CHECK IN ('push','manual','rollback','redeploy')`
    - `commit_sha, commit_message, image varchar`
    - `settings json NOT NULL, variables_nonce blob, variables_ciphertext blob`
    - `status CHECK IN ('queued','building','deploying','active','failed','cancelled','removed')`
    - `error varchar, build_log TEXT NOT NULL DEFAULT '', server_id integer`
    - `created_at, started_at, finished_at`
    - index `(status, created_at)`
  - `join_tokens(id, digest UNIQUE, roles json, expires_at, used_at, server_id NULL, created_at)`
  - `invites(id, digest UNIQUE, email, invited_by FK users, expires_at, accepted_at, created_at)` *(Reversed: migration 0003 drops it, decision 78.)*

- [ ] **Step 1: Write `TestMigrateFreshSchema`.** Migrate an empty database. Assert that the tables above exist, and that `apps`, `releases` and `builds` don't.
- [ ] **Step 2: Run** `cd server && go test ./internal/store -run TestMigrateFreshSchema`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - Write the schema and queries, run `go generate ./...`, and delete the packages and pages listed above.
  - The board's rows are services (by `services.server_id`). Its drift compares the active deployment's tag with the agent's `placements.version`. The labels `meridian.service` and `meridian.version` are what Kaji already writes as `service` and `version` for app `svc-<id>`.
  - Delete tests of removed code. Fix the rest.
- [ ] **Step 4: Run** `bin/ci`. Expected: all pass, except `e2e/projects.spec.ts`, deleted with the projects form. Task 15 brings back an e2e.
- [ ] **Step 5: Commit** `feat!: the database is the record; the infra repository and ci mode are gone`

---

### Task 2: Service settings and variables

**Files:**
- Create: `server/internal/service/{settings.go,variables.go,settings_test.go,variables_test.go}`

**Interfaces:**
- Produces:
  - Types:
    ```go
    type Settings struct {
        Source       Source  `json:"source"`
        BuildCommand string  `json:"build_command,omitempty"`
        StartCommand string  `json:"start_command,omitempty"`
        Port         int     `json:"port"`             // default 8080
        HealthPath   string  `json:"health_path,omitempty"`
        Restart      Restart `json:"restart"`
        AutoDeploy   bool    `json:"auto_deploy"`
    }
    type Source struct {
        Kind    string `json:"kind"` // "repo" | "image"
        Repo    string `json:"repo,omitempty"`    // owner/name
        Branch  string `json:"branch,omitempty"`
        RootDir string `json:"root_dir,omitempty"` // "" = repo root, no leading or trailing slash
        Image   string `json:"image,omitempty"`   // kind image: a full ref with tag
    }
    type Restart struct {
        Policy     string `json:"policy"` // "no" | "on-failure" | "always"
        MaxRetries int    `json:"max_retries"`
    }
    ```
  - `func Defaults(kind string) Settings`
  - `func (s Settings) Validate() error`
  - `func NeedsBuild(old, new Settings) bool`: true when Source, BuildCommand or StartCommand differ.
  - `func Seal(v *vault.Vault, serviceID int64, vars map[string]string) (nonce, ct []byte, err error)`, with AAD `service/<id>/deployment`.
  - `func Open(v *vault.Vault, serviceID int64, nonce, ct []byte) (map[string]string, error)`
  - `func Env(s Settings, vars map[string]string, names Names) map[string]string`: the user's variables, with Meridian's own names on top. `Names{Service, Project, PublicDomain string}`.
  - `var namePattern = regexp.MustCompile("^[a-z][a-z0-9-]{0,30}$")`: service and project names.
  - Variable names match `^[A-Za-z_][A-Za-z0-9_]*$`.

- [ ] **Step 1: Write the tests.**
  - `TestDefaults`: `Defaults("repo")` has `Port 8080`, `Restart{"on-failure",10}` and `AutoDeploy true`.
  - `TestValidate` (table):
    - A repo source without a branch fails: `branch is required`.
    - `RootDir` `"../x"` fails: `root directory can't leave the repository`.
    - `Port` `0` or `70000` fails.
    - An image source without a tag fails: `image needs a tag`.
  - `TestNeedsBuild`: a changed `HealthPath` gives false, and a changed `RootDir` gives true.
  - `TestEnvMeridianWins`: a user's `PORT=1` is replaced with `8080`.
  - `TestSealRoundTrip`. Also: opening with another service's ID fails.
- [ ] **Step 2: Run** `cd server && go test ./internal/service`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): service settings and sealed variables`

---

### Task 3: Team logins

> Reversed: Meridian is for one person (decision 78). Invites, the People page and `/api/people`, `/api/invites` and `/api/users/{id}` are gone; this task stays as history.

**Files:**
- Create:
  - `server/internal/api/people.go`
  - `web/app/(shell)/settings/people/page.tsx`
  - `web/app/(auth)/invite/[token]/page.tsx`
- Modify: `server/api/openapi.yaml`, `contributing/decisions.md` (decision 45 is superseded by a new decision: several logins, no roles)
- Test: `server/internal/api/people_test.go`

**Interfaces:**
- Produces these endpoints:
  - `GET /api/people` lists users and open invites.
  - `POST /api/invites {email}` returns `{url}`. The token is shown once and only its digest is stored.
  - `DELETE /api/invites/{id}`
  - `DELETE /api/users/{id}`: you can't remove yourself.
  - `POST /api/invites/accept {token, name, password}` makes a user and a session.
- Produces events: `user.invited`, `user.joined`, `user.removed`.

- [ ] **Step 1: Write the tests.**
  - `TestInviteAcceptOnce`: the second accept gets `410`.
  - `TestInviteExpires`: after 7 days, `410`.
  - `TestCannotRemoveSelf`: `422`.
- [ ] **Step 2: Run** `cd server && go test ./internal/api -run 'Invite|RemoveSelf'`. Expected: FAIL.
- [ ] **Step 3: Implement,** including the People page. It shows a list of users, an invite form, and a copy box for the link.
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: invite your team; everyone signs in as themselves`

---

### Task 4: The mesh in `kaji node`

**Files:**
- Create: `kaji/mesh/{mesh.go,kernel.go,userspace.go,firewall.go,mesh_test.go}`
- Modify:
  - `kaji/nodeapi/nodeapi.go` (adds `Mesh`)
  - `kaji/docker/client.go` (`EnsureNetwork` takes a subnet)
  - `kaji/internal/node/node.go` (applies the mesh before units)
  - `kaji/go.mod` (adds `golang.zx2c4.com/wireguard/wgctrl` and `golang.zx2c4.com/wireguard`)

**Interfaces:**
- Produces:
  - Types:
    ```go
    // nodeapi
    type Mesh struct {
        Address    string `json:"address"`    // "10.210.0.5/16"
        Subnet     string `json:"subnet"`     // "10.211.3.0/24"; "" on a server that runs no units
        ListenPort int    `json:"listen_port"` // 51820
        Peers      []Peer `json:"peers"`
    }
    type Peer struct {
        PublicKey  string   `json:"public_key"`
        Endpoint   string   `json:"endpoint"`    // "<public ip>:51820"
        AllowedIPs []string `json:"allowed_ips"` // its /32 mesh address, plus its subnet if any
    }
    ```
  - `Desired` gains `Mesh Mesh`, and `Revision` covers it.
  - `func mesh.Apply(ctx context.Context, m nodeapi.Mesh, privateKeyPath string) error`:
    - Creates or updates `wg0`: kernel when `wgctrl` can create a `wireguard` link, else `wireguard-go` on `/dev/net/tun`.
    - Sets peers and routes.
    - Adds iptables `DOCKER-USER` accept rules for `10.211.0.0/16` in both directions.
    - Idempotent.
  - `func mesh.Key(path string) (publicKey string, err error)`: makes or reads the private key, mode 0600.
  - `func (c *Client) EnsureNetwork(ctx context.Context, name, subnet string) error`: `subnet` `""` keeps today's behaviour. An existing network with another subnet is an error that names both.

- [ ] **Step 1: Write the tests.**
  - `TestPeersConfig`: the `wgtypes.Config` built from a `Mesh` replaces peers and has the right allowed IPs.
  - `TestKeyStable`: two calls give the same public key, and the file mode is 0600.
  - `TestEnsureNetworkSubnetMismatch` against the fake Docker.
  - `TestPassAppliesMeshFirst`: the node calls the mesh applier before any unit, through an injected `Mesh func(context.Context, nodeapi.Mesh) error` field on `Node`.
- [ ] **Step 2: Run** `cd kaji && go test ./mesh ./docker ./internal/node`. Expected: FAIL.
- [ ] **Step 3: Implement.** `kaji node` runs with `--network host --cap-add NET_ADMIN --device /dev/net/tun`. The Task 6 installer passes these.
- [ ] **Step 4: Run** `cd kaji && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(kaji): kaji node keeps its server on Meridian's WireGuard mesh`

---

### Task 5: Join, roles and pinned HTTPS

**Files:**
- Create:
  - `server/internal/join/{join.go,join_test.go}`
  - `kaji/pin/{pin.go,pin_test.go}`
  - `agent/pin.go` (a copy of the 30 lines, since the agent is its own module)
  - `web/app/(shell)/servers/add/page.tsx`
- Modify:
  - `server/internal/nodes/handler.go`: desired state carries `Mesh`.
  - `server/internal/api/servers.go`: roles, delete.
  - `torii/cmd/torii`: `--fallback-cert`, `--fallback-key`
  - `torii/internal/tlsconf/tlsconf.go`
  - `server/api/openapi.yaml`

**Interfaces:**
- Produces these types in `nodeapi`:
  ```go
  type JoinRequest struct {
      Token, Hostname, MachineID, PublicIP, WGPublicKey string
  }
  type JoinResult struct {
      ServerID    int64    `json:"server_id"`
      AgentToken  string   `json:"agent_token"`
      Roles       []string `json:"roles"`
      MeshAddress string   `json:"mesh_address"`
  }
  ```
- Produces these endpoints:
  - `POST /agent/join`: unauthenticated, takes the join token in the body. Answers `410` when the token was used or has expired.
  - `POST /api/join-tokens {roles}` returns `{command}`, the full copy-paste line:
    ```
    curl -fsSL https://raw.githubusercontent.com/bigint/meridian/<release tag>/install.sh | sh -s -- --role <roles> --join <MERIDIAN_URL> --token <t> [--pin sha256//<b64>]
    ```
    `--pin` is present when `MERIDIAN_PIN` is set.
  - `DELETE /api/servers/{id}` sets `deleted_at` and revokes its tokens.
- Produces these functions:
  - `func join.Join(ctx, st *store.Store, req nodeapi.JoinRequest, now time.Time) (nodeapi.JoinResult, error)`: allocates the lowest free `mesh_index`, plus a `node_index` when the roles include `node`. It makes a claimed per-server agent token.
  - `func join.Mesh(ctx, st, serverID int64) (nodeapi.Mesh, error)`: peers are every other live server with a key.
  - `func pin.Client(pin string) *http.Client`: `pin` `""` means system roots. Otherwise it accepts only a leaf certificate whose SPKI SHA-256 matches, as base64 after `sha256//`.
- Changes Torii: with `--fallback-cert`, a TLS hello with no SNI, an IP or an unmanaged host gets that certificate.

- [ ] **Step 1: Write the tests.**
  - `TestJoinOnce`.
  - `TestJoinAllocatesIndexes`:
    - Three joins give mesh indexes 1, 2 and 3.
    - Only node roles get node indexes 1, 2…
    - A deleted server's index is reused.
  - `TestMeshPeersExcludeSelfAndDeleted`.
  - `TestPinnedClientRefusesOtherCert`: an `httptest` TLS server with another pin gets an error naming the pin mismatch.
  - `TestFallbackCertForIP` in Torii.
- [ ] **Step 2: Run** `cd server && go test ./internal/join`, `cd kaji && go test ./pin` and `cd torii && go test ./internal/tlsconf`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - `meridian-agent`, `kaji node` and `kaji build` read `MERIDIAN_PIN` and use the pinned client.
  - Settings → Servers → **Add server** has role checkboxes and shows the command.
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: servers join with one line, over pinned HTTPS`

---

### Task 6: The installer

**Files:**
- Create:
  - `install.sh` (repo root, POSIX sh, `shellcheck`-clean)
  - `script/lab-install-e2e.sh`
  - `lab/install/` (Debian 12 and Ubuntu 24.04 systemd-in-Docker images for the lab)
- Modify:
  - `bin/ci`: adds a "Shell: shellcheck" step.
  - `.github/workflows/release.yml`: builds and publishes the `kaji` image, which now carries `buildctl` and `railpack`.

**Interfaces:**
- Consumes: `POST /agent/join` (Task 5).
- Produces:
  - Flags: `install.sh --role control[,builder][,node] | builder | node [--join URL --token T [--pin P]] [--version vX]`
  - `/etc/meridian/meridian.env` (0600) holds `SECRET_KEY_BASE`, `MERIDIAN_SECRETS_KEY`, `MERIDIAN_URL`, `MERIDIAN_PIN`, `MERIDIAN_TOKEN`, `MERIDIAN_SERVER_ID`.
  - It supervises with systemd units `meridian-<name>.service`, one per container, each running `docker run --rm --name <name> …`. Names: `meridian`, `torii`, `meridian-agent`, `kaji-node`, `kaji-build`, `buildkitd`, `registry`.

What it does, in order:
1. **Check the system.** Refuse anything but Ubuntu 22.04/24.04 or Debian 12/13, naming the OS. In LXC (`systemd-detect-virt -c` = `lxc`), check `/dev/net/tun` and whether Docker can run. If not, print the exact Proxmox lines (`features: nesting=1,keyctl=1` and the `lxc.cgroup2.devices.allow`/`lxc.mount.entry` pair for `/dev/net/tun`) and exit 1.
2. **Install Docker** from Docker's apt repo when it's missing, then write `/etc/docker/daemon.json` with `"insecure-registries":["10.210.0.0/16"]`. Merge if the file exists.
3. **For control:** generate the keys, and a self-signed certificate for the public IP (`openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -days 3650`). Set `MERIDIAN_PIN` from it, and `MERIDIAN_URL=https://<public ip>`. Start `meridian` and `torii` (with `--fallback-cert`). Register Meridian's own Torii route. Mint the control server's own join token with `docker exec meridian meridian join-token --roles <roles>` and join itself. Print the URL, the setup code (`meridian setup-code`) and the pin.
4. **For any role:** generate the WireGuard key with `docker run kaji mesh-key`, call `/agent/join` with `curl --pinnedpubkey`, write the env file, and start `meridian-agent` and `kaji-node`.
5. **For builder:** also start `buildkitd` (`moby/buildkit:<pinned version>`, `--privileged`), `registry` (`registry:3`, bound to the mesh address on `:5000`, a `/var/lib/meridian/registry` volume) and `kaji-build`.
6. **Re-running** with the same flags upgrades the images and restarts. It never makes new keys or a new identity.

- [ ] **Step 1: Write the lab e2e.** It boots three systemd containers on one Docker network: `control,builder`, `node` and `node`. It runs the installer in each and asserts:
  - Meridian answers on `https://` with the pinned certificate.
  - `wg show` on each box lists 2 peers.
  - A ping across the mesh works.
- [ ] **Step 2: Run** `script/lab-install-e2e.sh`. Expected: FAIL (no installer).
- [ ] **Step 3: Implement** `install.sh`, plus the `meridian join-token` and `meridian setup-code` subcommands in `server/cmd/meridian`.
- [ ] **Step 4: Run** `script/lab-install-e2e.sh` and `shellcheck install.sh`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: install.sh sets up a control plane, a builder or a node`

---

### Task 7: GitHub App from the UI, webhooks and a poll fallback

**Files:**
- Create:
  - `server/internal/github/{manifest.go,webhook.go,poll.go,*_test.go}`
  - `server/cmd/fake-github` (smaller: app manifest conversion, installations, repos, branches, commits, tarballs)
  - `web/app/(shell)/settings/github/page.tsx`
- Modify: `server/internal/githost` (reads credentials from `global_secrets`, not env vars), `server/internal/scheduler`

**Interfaces:**
- Produces:
  - `GET /api/github/manifest` returns `{url, manifest}`. The manifest has a webhook URL of `<MERIDIAN_URL>/github/webhook`, push events, and contents and metadata read permissions.
  - `GET /github/callback?code=` converts the code and stores `github_app_id`, `github_private_key`, `github_webhook_secret` and `github_slug` sealed in `global_secrets`.
  - `GET /api/github/repos` lists repos across installations. `GET /api/github/repos/{owner}/{repo}/branches` lists branches.
  - `POST /github/webhook` checks `X-Hub-Signature-256`, then on `push` to a service's branch calls `deployments.Queue`.
  - `func github.Poll(ctx, st, git, now)`: every 60 s, for services with `auto_deploy` on and not paused, it reads the branch head. When the head differs from `services.last_head`, it queues a deployment.
  - `githost.Host` gains `Tarball(ctx, repo, sha string) (io.ReadCloser, error)`, which follows GitHub's redirect.
- Consumes: `deployments.Queue` (Task 8).

- [ ] **Step 1: Write the tests.**
  - `TestWebhookBadSignature401`.
  - `TestWebhookPushQueuesOnce`: a webhook, then a poll of the same head, queues exactly one deployment.
  - `TestSkipCI`: a head message with `[skip ci]` updates `last_head` and queues nothing.
  - `TestPollPausedService`: no queue.
- [ ] **Step 2: Run** `cd server && go test ./internal/github`. Expected: FAIL.
- [ ] **Step 3: Implement,** including the GitHub settings page. It has a **Create GitHub App** button that posts the manifest form to github.com, then an **Install** link, then the connected installations.
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat: connect GitHub in one click; pushes arrive by webhook`

---

### Task 8: Projects, services and deployments API

**Files:**
- Create: `server/internal/deployments/{deployments.go,deployments_test.go}`, `server/internal/api/{services.go,services_test.go}`
- Modify: `server/internal/api/projects.go`, `server/api/openapi.yaml`

**Interfaces:**
- Consumes: Task 2's `service` package.
- Produces these functions:
  - `func deployments.Queue(ctx, st *store.Store, v *vault.Vault, serviceID int64, kind string, actorID *int64, commit Commit, now time.Time) (db.Deployment, error)`:
    - Snapshots the service's settings and sealed variables.
    - For a repo source, the status is `queued`.
    - For an image source, `image` is the settings' image and the status is `deploying`.
    - It cancels any other `queued` deployment of the service.
    - `Commit{SHA, Message string}`.
  - `func deployments.Rollback(ctx, st, v, deploymentID int64, actorID int64, now) (db.Deployment, error)`:
    - New kind `rollback`, with the old image, settings and variables, and status `deploying`.
    - Writes the settings and variables back to the service and clears its draft.
    - Sets `auto_deploy_paused_at`.
  - `func deployments.Apply(ctx, st, v, serviceID, actorID, now) (db.Deployment, error)`: promotes the draft. When `NeedsBuild` holds, or variables changed and the source is a repo, it queues with the current head (`last_head`). Otherwise it redeploys the active image with the new settings.
- Produces these endpoints:
  - `GET/POST /api/projects`, `GET/PATCH/DELETE /api/projects/{id}`
  - `POST /api/projects/{id}/services {name, source}`: creates it and queues the first deployment.
  - `GET /api/services/{id}` returns the settings, the draft, `pending_changes`, the active deployment, the `auto_deploy_paused` flag and the domain.
  - `PATCH /api/services/{id}/draft {settings}` validates and stores the draft.
  - `DELETE /api/services/{id}/draft`
  - `POST /api/services/{id}/apply`
  - `GET /api/services/{id}/variables` returns the values.
  - `PUT /api/services/{id}/variables {vars}` replaces them and sets `variables_changed_at`.
  - `GET /api/services/{id}/deployments` lists the last 50.
  - `POST /api/deployments/{id}/rollback`, `POST /api/deployments/{id}/cancel`, `POST /api/services/{id}/redeploy`
  - `POST /api/services/{id}/auto-deploy {paused:false}`
  - `DELETE /api/services/{id}`
  - `GET /api/deployments/{id}/build-log`
- Produces events: `service.created`, `service.deleted`, `deployment.queued`, `deployment.rolled_back`, `variables.changed`. Variable events carry names only.

- [ ] **Step 1: Write the tests.**
  - `TestQueueReplacesQueued`.
  - `TestApplyHealthPathOnlyRedeploys`: no build, and the image is unchanged.
  - `TestApplyRootDirBuilds`.
  - `TestRollbackPausesAutoDeploy`: then `github.Poll` with a new head queues nothing (use the Task 7 fake).
  - `TestRollbackRestoresVariables`.
  - `TestVariablesNeverInEvents`: no event's `details` contains a value.
- [ ] **Step 2: Run** `cd server && go test ./internal/deployments ./internal/api -run 'Queue|Apply|Rollback|Variables'`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): projects, services, staged changes and deployments`

---

### Task 9: Build jobs on the control plane

**Files:**
- Create: `server/internal/buildjobs/{handler.go,handler_test.go}`
- Modify:
  - `kaji/nodeapi/nodeapi.go` (adds `BuildJob`, `BuildResult`)
  - `server/cmd/meridian/main.go` (mounts the routes)

**Interfaces:**
- Produces these types:
  ```go
  type BuildJob struct {
      ID           int64  `json:"id"` // deployment id
      Repo         string `json:"repo"`
      Commit       string `json:"commit"`
      RootDir      string `json:"root_dir"`
      BuildCommand string `json:"build_command"`
      StartCommand string `json:"start_command"`
      Image        string `json:"image"` // <registry>/<project>-<service>:d<id>
  }
  type BuildResult struct {
      Digest string `json:"digest"`
      Error  string `json:"error,omitempty"`
  }
  ```
- Produces these endpoints. Each takes a token whose server has the `builder` role, otherwise `403`.
  - `POST /agent/builds/claim`: answers `204`, or `200 BuildJob` with the oldest `queued` deployment moved to `building`. The registry is the claiming builder's mesh address.
  - `GET /agent/builds/{id}/source`: streams `githost.Tarball`.
  - `POST /agent/builds/{id}/log`: text, at most 64 KiB a request. It is appended and capped at the last 1 MiB, and fanned out to `/live` for `build:<id>`. It answers `409` once the deployment is `cancelled`.
  - `POST /agent/builds/{id}/finish BuildResult`:
    - On success: `image = <ref>@<digest>`, status `deploying`. Any older `deploying` deployment of the service becomes `removed`.
    - With an error: status `failed`.
- On startup, Meridian moves deployments left `building` for more than 2 minutes with no log back to `queued`.

- [ ] **Step 1: Write the tests.**
  - `TestClaimNeedsBuilderRole`.
  - `TestClaimOldestFirst`.
  - `TestLogCapped`.
  - `TestLogAfterCancel409`.
  - `TestFinishWithErrorKeepsActive`: the previous `active` deployment stays `active`.
- [ ] **Step 2: Run** `cd server && go test ./internal/buildjobs`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): builders claim build jobs and stream logs`

---

### Task 10: `kaji build`

**Files:**
- Create: `kaji/internal/build/{build.go,plan.go,tar.go,*_test.go}`, `kaji/cmd/kaji/build.go`
- Modify: `kaji/Dockerfile` (adds pinned `buildctl` and `railpack` binaries)

**Interfaces:**
- Consumes: Task 9's endpoints and `pin.Client`.
- Produces:
  - `kaji build` reads `MERIDIAN_URL`, `MERIDIAN_TOKEN`, `MERIDIAN_PIN` and `BUILDKIT_HOST` (default `tcp://buildkitd:1234`). It claims every 3 s.
  - `func build.Plan(dir string, job nodeapi.BuildJob) ([]Cmd, error)`:
    - With a `Dockerfile` in `dir/RootDir`: one `buildctl build --frontend dockerfile.v0 --local context=<root> --local dockerfile=<root> --output type=image,name=<image>,push=true,registry.insecure=true`.
    - Otherwise: `railpack prepare <root> --plan-out <tmp>/railpack-plan.json [--build-cmd C] [--start-cmd S]`, then `buildctl build --frontend gateway.v0 --opt source=ghcr.io/railwayapp/railpack-frontend:<pinned> --local context=<root> --local dockerfile=<tmp> --opt filename=railpack-plan.json --output …` as above.
    - A missing root directory is an error: `root directory "<dir>" isn't in the repository`.
  - `func build.Untar(r io.Reader, dir string) error`: gunzips, strips the first path element, and refuses `..`, absolute paths and links that leave `dir`.
  - The digest comes from `buildctl --metadata-file`, key `containerimage.digest`.
  - Output from each command streams to the log endpoint in batches every 1 s. A `409` kills the running process group and ends with `cancelled`.

- [ ] **Step 1: Write the tests.**
  - `TestPlanBuilder`: a Dockerfile repo, a Railpack repo, a root directory, a missing root directory, and custom commands passed to `railpack`.
  - `TestUntarStripsTopAndRefusesEscape`.
  - `TestBuildCancelStopsBuildctl`: a fake `buildctl` script sleeps, the fake server answers `409`, and the process is gone within 2 s.
- [ ] **Step 2: Run** `cd kaji && go test ./internal/build`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd kaji && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(kaji): kaji build builds with BuildKit, using Railpack when there's no Dockerfile`

---

### Task 11: Placement and the structured node contract (server side)

**Files:**
- Create: `server/internal/placement/{placement.go,placement_test.go}`, `server/internal/desired/{desired.go,desired_test.go}` (new)
- Modify: `kaji/nodeapi/nodeapi.go` (the new `Unit`), `server/internal/nodes/handler.go`

**Interfaces:**
- Produces these types:
  ```go
  type Unit struct {
      Key         string            `json:"key"`        // svc-<service>-0
      Service     int64             `json:"service"`
      Deployment  int64             `json:"deployment"`
      Image       string            `json:"image"`      // repo:tag, as built
      Command     []string          `json:"command,omitempty"`
      Env         map[string]string `json:"env"`
      Port        int               `json:"port"`
      Domains     []string          `json:"domains"`
      HealthPath  string            `json:"health_path,omitempty"`
      Restart     Restart           `json:"restart"`
      Fingerprint string            `json:"fingerprint"`
  }
  type Restart struct {
      Policy     string `json:"policy"`
      MaxRetries int    `json:"max_retries"`
  }
  ```
  - `Files`, `ConfigPath`, `Destination`, `Version`, `Secrets`, `Connector` and `Node` go away.
  - `UnitReport` becomes `{Key, Deployment int64, Fingerprint, Status, Error, At}`.
- Produces these functions:
  - `func placement.Place(ctx, st, serviceID int64) (serverID int64, err error)`: keeps `services.server_id` if that server is live, not deleted and still a node. Otherwise it picks the live node with the most free memory from its last snapshot (ties go to the lowest ID), stores it, and sets the domain.
  - `func desired.For(ctx, st, v *vault.Vault, serverID int64) (nodeapi.Desired, error)`:
    - Units: each service placed on this server, with its newest `deploying` or `active` deployment. When the deployment has a start command, `Command` is `["sh","-c",<start command>]`.
    - Remove: keys this server reported that are no longer placed here.
    - Mesh: from `join.Mesh`.
- Deployment status from reports: `succeeded` moves `deploying` to `active` and the service's previous `active` to `removed`. `failed` moves it to `failed` with the error.

- [ ] **Step 1: Write the tests.**
  - `TestPlacementMostFreeMemory`.
  - `TestPlacementSticky`.
  - `TestPlacementSkipsDeletedNode`: then `desired.For(old)` lists the key in `Remove`.
  - `TestDesiredEnvHasMeridianNames`.
  - `TestReportSucceededPromotes`.
  - `TestReportFailedKeepsPreviousActive`.
- [ ] **Step 2: Run** `cd server && go test ./internal/placement ./internal/desired ./internal/nodes`. Expected: FAIL.
- [ ] **Step 3: Implement.** Placement runs when a deployment enters `deploying`.
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(server): Meridian places services on nodes and serves structured units`

---

### Task 12: `kaji node` applies structured units

**Files:**
- Create: `kaji/internal/node/unit.go`
- Modify:
  - `kaji/internal/node/node.go` (drops `appconfig` files and the connector logic)
  - `kaji/appconfig/config.go` (`Role.Restart`)
  - `kaji/internal/deploy/run.go` (`spec` passes the restart policy)
- Test: `kaji/internal/node/node_test.go`, `unit_test.go`

**Interfaces:**
- Consumes: Task 11's `nodeapi.Unit` and Task 4's subnet network.
- Produces:
  - `func configFor(u nodeapi.Unit) (*appconfig.Config, version string)`:
    - `App` is `svc-<service>`, `Image` is the ref before the tag, and `version` is the tag.
    - It has one role `web`, with `Hosts` `["local"]`, `Port`, `Cmd`, `Env.Clear` from `Env`, and `Restart`.
    - When `Domains` is non-empty, it sets `HTTP{Hosts: Domains, TLS: true, HealthPath}`.
  - `deploy.RunHost(ctx, cfg, "local", docker, Options{Version: version, …})` does the work.
  - `appconfig.Role` gains `Restart string` (Docker form: `"no"`, `"always"`, `"on-failure:10"`). `spec()` uses it, and `""` keeps `unless-stopped`.
- `kaji node` never removes a Torii route whose name doesn't start with `svc-`. That keeps Meridian's own route safe on a one-box install.

- [ ] **Step 1: Write the tests.**
  - `TestConfigForUnit`: the restart is `"on-failure:10"`, there is no HTTP when there are no domains, and the command passes through.
  - `TestPassDeploysStructuredUnit` with the fake Docker.
  - `TestRemoveLeavesForeignToriiRoutes`.
- [ ] **Step 2: Run** `cd kaji && go test ./internal/node ./internal/deploy`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** `cd kaji && go test -race ./...`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(kaji): kaji node runs Meridian's services from structured units`

---

### Task 13: The web app: projects, services and deployments

**Files:**
- Create, under `web/app/(shell)`:
  - `projects/page.tsx` (rewrite)
  - `projects/[id]/page.tsx`: service cards with status, domain and last deploy.
  - `projects/[id]/new/page.tsx`: **GitHub repo** (repo and branch pickers from Task 7) or **Image**.
  - `services/[id]/{page.tsx,deployments.tsx,variables.tsx,settings.tsx,logs/page.tsx,pending-banner.tsx,actions.ts}`
  - `deployments/[id]/page.tsx`: build log live from `/live`, `build:<id>`.
- Modify: `web/components/sidebar.tsx` (Projects, Board, Map, Servers, Activity, Settings), `web/lib/api` (regenerated)
- Test: `web/app/(shell)/services/actions.test.ts`

**Interfaces:**
- Consumes: the Task 8 and Task 9 endpoints.
- Service page tabs: **Deployments** (list, Rollback, Cancel, Redeploy), **Variables** (an editable table plus a raw `.env` paste box; values hidden until **Show**), **Settings** (the sections and order of spec decision 2, limited to this milestone's fields: Source, Build, Networking (the generated domain, read-only), Deploy (health check path, restart policy) and Danger) and **Logs** (the existing logs viewer, on the service's container).
  > Reversed: variables are the table only, with no `.env` paste box (commit 1f940c0).
- The pending banner shows `N changes` (draft fields plus "variables") with **Deploy** and **Discard**. A paused auto-deploy shows `Auto-deploy is off since the rollback on <date>.` with **Turn back on**.

- [ ] **Step 1: Write the test.** `actions.test.ts`: `saveDraft` sends only the edited settings, and `applyChanges` posts to `/apply` and redirects to the deployment.
- [ ] **Step 2: Run** `cd web && pnpm test services`. Expected: FAIL.
- [ ] **Step 3: Implement,** following the components and patterns of the existing app page and settings page.
- [ ] **Step 4: Run** `cd web && pnpm lint && pnpm typecheck && pnpm test`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(web): projects, services, staged changes and deployments`

---

### Task 14: Docs and README

**Files:**
- Modify:
  - `README.md`: install, principles and how it works. Principle 1 becomes "The database is the record". Principles 2–4 become: builds on the builder; nodes pull, Meridian never connects in; variables encrypted at rest.
  - `contributing/architecture.md`
  - `docs/quickstart.mdx`, `docs/install.mdx`, `docs/concepts/how-it-works.mdx`
  - `docs/reference/environment.mdx`
  - `docs/docs.json`
  - `contributing/decisions.md`: new decisions for the database as the record, installer roles, the mesh and the generated domains.
- Create:
  - `docs/guides/services.mdx`: new service, settings, variables, deploys and rollback.
  - `docs/guides/servers.mdx`: roles, adding a server, Proxmox LXC.
  - `docs/reference/install-script.mdx`

- [ ] **Step 1: Write the pages.** Each says only what this milestone ships. Wildcard domains, custom domains, replicas, databases and private DNS are under "Coming next".
- [ ] **Step 2: Run** `bin/docs` and open the quickstart. Expected: the build passes with no broken links (`mint broken-links`).
- [ ] **Step 3: Commit** `docs: install, services and servers for the self-hosted platform`

---

### Task 15: End to end

**Files:**
- Create: `script/lab-platform-e2e.sh`, `web/e2e/services.spec.ts`
- Modify: `web/e2e/serve.sh` (the new fake GitHub)

- [ ] **Step 1: Write `services.spec.ts`.**
  - Create a project.
  - Add a service from the fake GitHub's `acme/hello`.
  - See a `queued` deployment.
  - Change the health check path and see "1 change", then Deploy.
  - Roll back and see the auto-deploy-off notice.
- [ ] **Step 2: Write `lab-platform-e2e.sh`.** It runs on top of `lab-install-e2e.sh`'s three boxes:
  - Connect a local Git repo served by the fake GitHub, with a two-file Node app and no Dockerfile.
  - Wait for `active`.
  - `curl --resolve` the generated domain to node 2's IP and expect `200`.
  - Push a change and expect the new body.
  - Roll back and expect the old body.
- [ ] **Step 3: Run** `cd web && pnpm e2e` and `script/lab-platform-e2e.sh`. Expected: PASS.
- [ ] **Step 4: Run** `bin/ci`. Expected: PASS.
- [ ] **Step 5: Commit** `test: the platform end to end, from install to rollback`

---

## Deviation from the spec, to confirm

**The wildcard base domain moves to milestone 2.** A wildcard record pointing at several nodes needs every node to route every service and to share certificates. Both arrive in milestone 2, with cross-node proxying and central ACME. In this milestone a service gets an `sslip.io` name on the node it runs on, which works with no DNS setup at all.
