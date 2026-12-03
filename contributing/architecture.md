# Architecture

Meridian is one container: a Go server and the Next.js app it runs. It reads Kaji configs from Git, and it reads running containers from a small agent on each server. It writes only to Git, and to its own database for the projects that deploy with nodes. For a `ci` project the CI provider runs Kaji. For a `nodes` project a `kaji node` on each server does. Nothing else does.

The Go server is what the world talks to. It serves the JSON API under `/api/`, the agents' `/agent/snapshots` and `/cable`, the browsers' `/live`, and `/up`, and passes every other request to the Next.js server it starts as a child on `127.0.0.1:3001`. The pages are React server components that call the API on each request; Next.js holds no state and no secrets. SQLite is the only database, with one writer.

```mermaid
flowchart TB
  browser([Browser])
  meridian["Meridian: the Go server, Next.js and SQLite in one container"]
  github[("GitHub: infra repository")]
  ci["GitHub Actions: meridian-deploy.yml runs Kaji"]
  servers["Servers: Torii, apps and meridian-agent"]

  browser -- HTTPS --> meridian
  meridian -- "commits, pull requests, sealed secrets" --> github
  meridian -- "polls every 30 seconds" --> github
  github -- "a version file changed" --> ci
  ci -- "kaji deploy over SSH" --> servers
  servers -- "agent snapshots and /cable, outbound only" --> meridian
```

Meridian never opens a connection to a server. The agent reads Docker read-only and connects out to Meridian. CI connects to the servers over SSH, or, for a `nodes` project, a node connects out to Meridian and works through its own Docker socket (see [Nodes](#nodes)). Meridian learns of pushes and CI runs by polling GitHub every 30 seconds. GitHub never calls Meridian, so Meridian needs no public address for GitHub.

## What should run comes from Git

A sync reads one project's infra repository and records which app should run where, at which version.

```mermaid
sequenceDiagram
  participant T as Trigger
  participant M as Meridian
  participant G as GitHub
  T->>M: reconcile or Sync now
  M->>G: branch head, with ETag
  G-->>M: 304 if unchanged
  M->>G: tree, then new blobs only
  M->>M: parse configs with kaji/appconfig
  M->>G: version file history, then its texts in GraphQL batches
  M->>M: one write transaction
```

1. A sync starts three ways.
   - The scheduler (`server/internal/scheduler`) looks at every project every 30 seconds and syncs the ones nothing is syncing, so a long sync never gathers a queue of polls.
   - **Sync now** on a project page asks for a forced sync, which syncs even when the head hasn't moved.
   - A deploy or a rollback that finds the version file changed in Git asks for one. So does adding a project, or saving a new repository, branch, installation ID or config paths.

   A sync reads Git, then polls the branch's recent workflow runs. The scheduler runs at most one per project, so one repository has one writer, at most four at once across projects, and lets one hold its project for up to 30 minutes, longer than the slowest first sync. See [decision 54](decisions.md#54-version-files-are-read-in-graphql-batches-and-a-poll-never-queues).
2. The sync reads the default branch's head SHA. If it equals the last synced SHA, the sync stops there. Each GitHub read carries the last answer's ETag, so an unchanged repository answers `304`, which costs no rate limit.
3. The sync reads the tree at that SHA and keeps the paths that match the project's `config_globs`. A matched `deploy/web.staging.yml` beside a matched `deploy/web.yml` is a destination file, not a config. Matched `.yml` and `.yaml` files count. Blobs are fetched by SHA and cached by SHA, so a blob that hasn't changed is never fetched again.
4. The configs are parsed in process, from memory, by `kaji/appconfig` (`server/internal/appconfigs`), the same package `kaji deploy` loads them with, so Meridian sees what Kaji sees: destinations, roles, accessories, hostnames and secret names. A config is plain YAML with no templating, so parsing runs nothing from the repository. Before anything is written, a config that names too many hosts, roles, accessories or secrets is refused as that config's error (`server/internal/sync/limits.go`).
5. For each app whose config, destination file or version file changed, the sync reads its releases: the last 20 commits to its version file. What the file held at each new commit is read for every app at once, through GraphQL, 100 files to a request. Without a version file, a release is a commit to the destination file, or to the config when there is no destination, named by its short SHA. Secret names come from the configs' `env.secret` and `registry.password`; Meridian never reads a value.
6. Every GitHub read happens before the database transaction, which only writes. SQLite has one writer, and a write lock held across hundreds of API calls would stall every snapshot and sign-in. The transaction upserts these records:
   - `App`: one per config and destination.
   - `Server`: found by hostname, or created as a placeholder until an agent claims it.
   - `Assignment`: one per app, server and role.
   - `Release`: one per commit found in step 5.
   - `SecretName`: one per secret name, with the apps that read it.
7. Parse errors are stored on the project with file, line and message. A config that fails to parse keeps its app as the last good parse left it, with its deploys and releases. Only an app whose config is gone from Git is removed.
8. A GitHub error stops the sync and is kept on the project as `sync_error`. A sync that reads both the head and the workflow runs sets `checked_at` and clears the error. A project whose `checked_at` is more than two minutes old is unsynced: **Needs attention** lists it first, whether GitHub failed or the sync never ran. Once GitHub says too many requests, the adapter sends nothing more with that installation or token until the time GitHub gave. See [decisions 52 and 53](decisions.md#52-a-failed-read-of-github-belongs-to-the-project-not-the-job).

## What does run comes from the agents

1. Every 15 seconds, give or take 20%, each agent POSTs a snapshot to `/agent/snapshots`. A snapshot lists the containers with Kaji's labels, with their state, health and version, plus the server's labels and its machine ID.
2. The endpoint checks the bearer token's SHA-256 digest, refuses a body over 1 MiB, validates the snapshot, queues it and returns `202`. It allows 120 snapshots a minute per token, or per token and machine for a fleet token, with 12,000 a minute for the whole fleet token. The queue holds 4,000 snapshots; past that the endpoint answers `429`, so a burst never blocks requests or grows memory.
3. One goroutine applies the queue (`server/internal/ingest`): for each snapshot it finds or claims the server, upserts its placements in one transaction, deletes the placements that have gone, and touches `last_seen_at`.
4. If anything changed, the live hub tells open pages to refresh, at most once every 2 seconds. Each page also refreshes every 30 seconds while it is shown, so a server whose agent goes quiet turns stale on screen without a snapshot.

The agent also holds a WebSocket to `/cable`, authenticated with the same token, speaking Action Cable's JSON protocol, which v0.1 agents already speak, and subscribes to `AgentChannel` with its machine ID. Meridian sends watch and tail leases down it while someone has a server page, logs or traffic open, and the agent sends stats frames and log batches back. The live hub (`server/internal/live`) passes them to the browsers reading them on `/live`, and stores nothing. A browser may read logs or traffic only with a grant the page's API call signed for that user and exactly those containers. Snapshots stay the only writer. See [Agent protocol](../docs/reference/agent-protocol.mdx) for the frames and their limits.

## Drift is the difference between the two

Drift is computed when it is read, never stored. The board (`server/internal/fleet`) works out a state for each app, server and role that Git assigns, and for each running container that Git doesn't assign. A cell shows its worst role, so a stopped `job` container isn't hidden by a running `web` one.

| State | Mark | Means |
| --- | --- | --- |
| In sync | `✓` | Running exactly the version Git says. |
| Drifted | `≠` | Running, but not the version Git says. A deploy may be rolling out, or stopped part-way. |
| Missing | `✕` | Git says it should run here, but nothing is running. |
| Stray | `?` | Running here, but Git doesn't put it here. |
| Stale | `…` | The server's agent has gone quiet, so Meridian can't tell what runs there right now. |
| Unknown | `–` | Nothing to compare yet: no agent on the server, or no version file for the app. |

In the board's grid a cell shows the version it runs. A missing cell shows `✕`, a drifted one `≠` and the version, and an unknown one `–`. A stray cell has a dotted border, and a stale or unknown one a dashed border.

The state is decided in this order:

1. The server's agent has never reported: `unknown` if Git assigns the app there, and no cell otherwise.
2. The agent has been silent for more than three of its intervals, and never under 45 seconds: `stale`.
3. Git doesn't assign the app there but a container runs: `stray`.
4. Git assigns it and nothing runs: `missing`.
5. The app has no comparable release: `unknown`.
6. Every running container has the newest release's version: `in_sync`. Otherwise: `drifted`.

**Needs attention** ranks `missing`, `drifted`, `stray`, then `stale`, after any project Meridian can't read, which comes first. The board, the map and a place's worst state all use that one order.

## Changes go to Git, never to servers

```mermaid
sequenceDiagram
  actor D as You
  participant M as Meridian
  participant G as GitHub
  participant CI as CI
  participant S as Servers
  participant A as Agents
  D->>M: Deploy web v42
  M->>G: commit deploy/web.version
  G->>CI: push runs the workflow
  CI->>S: kaji deploy --version v42
  M->>G: poll the workflow's runs
  M->>M: queued, in_progress, completed
  A->>M: snapshot: web runs v42
  M->>M: cells turn in sync
```

- **Deploy** is a contents-API commit to the app's version file, `<config>.version` or `<config>.<destination>.version`. It passes the file's current blob SHA, so a concurrent change fails instead of being overwritten. The message is `deploy(<service>[-<destination>]): <version>`, then a `Meridian-Actor: Name <email>` trailer.
- **Roll back** reverts the newest release only. Meridian checks with Git that the release is still the newest commit to the version file, then writes the content the file had at that commit's parent. The message is `rollback(<service>[-<destination>]): <previous version>`, with `This reverts commit <sha>.` in the body and the same trailer.
- **Redeploy** changes no file. It dispatches the deploy workflow (`workflow_dispatch`) with the version the version file holds at that moment.
- **New apps, tunnel connector changes and the CI workflow** arrive as pull requests on a `meridian/<slug>-<hex>` branch. A project setting commits them straight to the default branch instead.
- **Deploy status** comes from the deploy workflow's runs (`.github/workflows/meridian-deploy.yml`; other workflows are ignored). Runs arrive through the 30-second poll, which hands each to the sync's run tracker (`server/internal/sync/runs.go`). A run is matched to apps by its `head_sha`; a dispatched run is matched by its run name, `deploy <config> <destination>`. A `Deploy` moves through `pending`, `queued`, `in_progress` and `completed`.
- **Per-server progress** comes from the agents, not from CI. Kaji deploys every host in one CI job, so a server is done when its agent reports the target version running there.

## Nodes

A project's `deploy_mode` is `ci` or `nodes` ([decision 62](decisions.md#62-deploy-mode-is-a-project-setting)). Everything here applies to `nodes` projects only. The design is [the spec](specs/2026-12-02-platform-phase-1-design.md).

```mermaid
sequenceDiagram
  participant N as kaji node
  participant M as Meridian
  participant D as Docker (local)
  loop about every 5 s
    N->>M: GET /agent/desired (If-None-Match: revision)
    M-->>N: 200 Desired, or 304
  end
  N->>M: POST /agent/reports (applying)
  N->>D: pull, deploy, Torii health switch
  N->>M: POST /agent/reports (succeeded or failed)
```

- **Desired.** `server/internal/desired` builds one `nodeapi.Desired` per server from the database: a `Unit` for each app that Git places on it (a role, or an accessory, in the config's `hosts:`), with the config's files, the version, and the secrets that server's units need. The types are in `kaji/nodeapi`, which the server and Kaji share. `Revision` is a hash of the units' fingerprints and the removals, and is the ETag. `GET /agent/desired` answers only a per-server token that an agent's snapshot has bound to a server; anything else gets `403`.
- **Reports.** A node posts what it did for each unit: `applying`, `succeeded`, `failed` or `removed`. `server/internal/nodes` stores the newest one per server and unit in `unit_reports`, and its `deploys.go` turns reports into a deploy's status. A report counts only if it was sent at or after the deploy was created. The body is at most 256 KiB and an error at most 4 KiB.
- **Status.** A deploy is `in_progress` once any assigned server reports `applying` at its version, `completed/success` when every assigned server reports `succeeded` at it, and `completed/failure` when any reports `failed`. Workflow runs are not polled for a `nodes` project. A push that puts a new version in a version file, with no action of Meridian's, gets a deploy row from the sync, for the newest new release only.
- **Secrets.** `server/internal/vault` seals a value with AES-256-GCM under `MERIDIAN_SECRETS_KEY`, with `<project id>/<name>` as the associated data, and `secret_values` holds the nonce and ciphertext. A unit gets only the names its server's roles and accessories read, and the registry password when something there pulls from it. A unit with a name that has no value is left out and shown as a problem on the app's page, never run with an empty value.
- **Removal.** Desired's `Remove` lists a unit's key only when this server reported that unit, its project is still `nodes`, and no app of the project has the key any more. A node removes an app's containers and Torii services only for keys listed there. It never removes accessories. A fetch error, a project switched back to `ci`, or a deleted project changes nothing.
- **A node alone.** Between fetches, and while Meridian is unreachable, a node keeps what runs. Units that failed are retried every 60 seconds. It keeps what it applied in `state.json`, and on start releases any deploy lock held by its own `kaji-node@<hostname>`.
- **Spec changes.** Kaji labels app containers `meridian.spec.hash` with a hash of the whole spec they were created from (image, env, labels, volumes and the rest), and replaces a container whose version matches but whose spec hash doesn't. This holds for CI deploys too, where a rotated secret applies on the next deploy. On `nodes`, a unit's secrets are in its fingerprint, so setting or rotating a secret re-applies every unit that reads it on the node's next poll, accessories included.
- **Reports a node keeps.** A node keeps each unit's newest status that Meridian hasn't accepted in `state.json`, and sends them again, in one post, at the start of each pass. A refused post stops the rest until the next pass, or until a `429`'s `Retry-After` has passed. Meridian's upsert makes a repeat harmless.
- **Configs stay put.** A `nodes` project refuses a change to its repository, branch or config globs, since an app the new settings no longer match would be removed from its servers. Switching to `ci` in the same update is allowed.
- **Commits.** Version commits on a `nodes` project carry `[skip ci]`, so a leftover `meridian-deploy.yml` isn't started by Meridian's own commits.

## Builds

A `nodes` project can have Meridian build an app's image ([decision 68](decisions.md#68-builds-run-over-ssh-on-one-build-server)). The design is [the spec](specs/2026-12-03-platform-phase-2-design.md).

- **Roles.** A server's role is `node`, `build` or none ([decision 67](decisions.md#67-servers-have-roles)). Only one server is the build server, with an SSH address, user and port. `hosts: ["*"]` places an app on every `node` server ([decision 70](decisions.md#70-means-every-node)).
- **Poll.** On each sync of a `nodes` project, for each app with Build on push, Meridian lists the newest 20 commits of the source repo's default branch and builds the newest whose message lacks `[skip ci]`. A newer commit supersedes older queued builds. Meridian's own version-file commits carry `[skip ci]`, which stops a loop when the source repo is the infra repo.
- **Build.** One build runs at a time. Meridian fetches the commit's tarball from GitHub with the installation token, strips the top directory, and posts it to the build server's Docker `/build` over SSH. The context is the whole repo and the file is the root `Dockerfile`, with no build arguments or secrets. The tag is the 7-character short SHA, and the image is pushed to the config's registry with the vault password named by `registry.password`. The log keeps its last 1 MiB. Cancel works on a queued or running build.
- **SSH.** The key is ed25519, generated by Meridian and sealed under `MERIDIAN_SECRETS_KEY`. Host keys are pinned on first use. A changed key, including a change of key type, leaves builds queued until the operator accepts it.
- **Queued, or failed.** No build server, an unreachable one, a failed Docker ping or a changed host key leaves builds queued, with the reason shown. A failure after connecting fails only that build.
- **Switches.** Build on push is per app and Deploy on push is per destination ([decision 69](decisions.md#69-build-and-deploy-on-push-with-roll-back-pausing-it)). Sync reads a `meridian.build_on_push` label from a config when it first creates the app, which is how New app starts a new app with both on. Roll back turns Deploy on push off.
- **Connector order.** In a `nodes` project the tunnel's one `cloudflared` accessory has `hosts: ["*"]`. A node starts it only after all its app units succeeded and removes it before any app ([decision 71](decisions.md#71-the-tunnel-connector-starts-last-and-stops-first)).

## Background work

There is no job queue. The Go server does its background work in its own process, and none of it survives a restart, because none of it needs to.

| What | When | Where |
| --- | --- | --- |
| Syncs | Every 30 seconds per project, and on demand | `server/internal/scheduler`, then `server/internal/sync` |
| Expired sessions deleted | Every hour | `server/internal/scheduler` |
| Snapshots applied | As they arrive, one at a time | `server/internal/ingest` |
| Pages told to refresh | At most every 2 seconds, when something changed | `server/internal/live` |
| Leases and live lines | While someone reads | `server/internal/live` |
| The Next.js server | Started with the Go server, restarted if it stops | `server/internal/web` |

## Domain model

These are the tables in `server/internal/store/migrations/0001_schema.sql`. Queries are SQL in `server/internal/store/queries/`, turned into Go by sqlc.

| Model | What it is |
| --- | --- |
| `Account` | The single row that holds settings: where Meridian runs. |
| `User` | The one account: name, email and a bcrypt password digest. It can do everything. |
| `Session` | One signed-in browser. |
| `Project` | One infra repository. It holds the GitHub installation, branch, config globs, the last synced SHA and parse errors. |
| `App` | One Kaji config and destination. It holds the service (the config's `app`), config path, kind, hostnames, roles, accessories, secret names and source repository. |
| `Server` | One machine, unique by the `machine_id` its agent reports, and by hostname before that. It holds labels, location, agent version, interval and last-seen time. |
| `Assignment` | An app that Git says should run on a server, in a given role. |
| `Placement` | A container that an agent says is running on a server. The row is upserted, never appended. |
| `Release` | One commit that changed what an app should run. It holds version, SHA, author, time and message. |
| `Deploy` | One CI run for one app: a deploy, rollback or redeploy, with its status. |
| `SecretName` | The name of a secret and the apps that reference it. **It never holds a value.** |
| `AgentToken` | A bearer token, stored only as a SHA-256 digest, either bound to one server or a fleet token. |
| `Event` | The audit trail of everything Meridian did, and who did it. |

Some of what Meridian shows has no table. The board, drift and the world map are computed from the tables (`server/internal/fleet`). Tunnels and accessories are read from configs and placements (`server/internal/tunnels`). Deploys, rollbacks and proposals are in `server/internal/actions`. `server/internal/appconfigs` reads configs, and `server/internal/githost` is the only code that talks to GitHub.

## Code map

| Path | What it is |
| --- | --- |
| `server/api/openapi.yaml` | The API contract. The Go handlers and the web app's types are generated from it. |
| `server/cmd/meridian` | The binary: the server, `setup-code`, `check-config` and `agent-token`. |
| `server/internal/api` | The HTTP surface: middleware, the API handlers, `/cable` and `/live`. |
| `server/internal/store` | SQLite: the schema, migrations, sqlc queries and the column types. |
| `web/app` | The Next.js pages, with server actions for forms. |
| `web/components`, `web/lib` | Shared pieces, the API client and the live clients. |
| `agent/` | `meridian-agent`. |
| `kaji/` | Kaji, the deployer, and `kaji/appconfig`, the config format the server reads too. |
| `torii/` | Torii, the proxy on each server. |

## Kaji and Torii

Kaji (`kaji/`) is Meridian's deployer and Torii (`torii/`) the proxy it drives, both Go modules of this repository, released with Meridian. The design, the config format and the deploy steps are in [the spec](specs/2026-12-02-kaji-torii-design.md). What the rest of Meridian relies on:

- **Configs.** `kaji/appconfig` loads a base config and its destination overlay, merged key by key. It is plain YAML with no templating, and unknown keys are errors with a file and line. The server imports the same package (`server/internal/appconfigs`), so Meridian reads exactly what `kaji deploy` would.
- **Container names and labels.** An app container is named `<app>-<role>[-<destination>]-<version>` and labelled `service=<app>`, `role` and `destination`. The agent reads the version back from the end of the name. An accessory is named and labelled `service=<app>-<accessory>`. Kaji keeps the newest five stopped containers of a role.
- **The proxy.** One container named `torii` per server, on the `meridian` network, ports 80 and 443. The agent recognises it by name. Kaji drives it with `docker exec torii torii deploy …`; it has no network-facing admin port.
- **Request lines.** Torii logs one JSON line per request, with `msg: "Request"`, `service` (`<app>-<role>[-<destination>]`), `target` (`<container short id>:<port>`), `duration` in nanoseconds, `status`, `method`, `host`, `path`, `query`, `remote_addr`, and `req_<header>` for each header in `log_request_headers`. The traffic view reads these (`web/lib/logs/structured.ts`).
- **Secrets.** Kaji reads every secret a config names from its environment, before it touches a host. In CI the workflow exports every repository secret. Meridian never sees a value.
