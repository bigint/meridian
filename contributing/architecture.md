# Architecture

Meridian is a self-hosted platform in three roles. The **control plane** is one container: a Go server, the Next.js app it runs, and SQLite, which is the record of everything. The **builder** runs `kaji build`, BuildKit and a registry. **Nodes** run `kaji node`, Torii and the services. Every server also runs `meridian-agent`. Every server polls the control plane over HTTPS, and the servers reach each other over a WireGuard mesh that Meridian manages. The design is [the spec](specs/2026-12-03-self-hosted-railway-design.md), and milestone 1 is [its plan](plans/2026-12-03-self-hosted-railway-m1.md).

The Go server is what the world talks to. It serves the JSON API under `/api/`, the machine endpoints under `/agent/` and `/cable`, GitHub's `/github/webhook` and `/github/callback`, the browsers' `/live`, and `/up`, and passes every other request to the Next.js server it starts as a child on `127.0.0.1:3001`. The Next.js server renders only the document and the shell; each page's view reads the API from the browser with React Query and changes it through the same API. Next.js holds no state and no secrets, and never calls the API itself. SQLite is the only database, with one writer.

```mermaid
flowchart TB
  browser([Browser])
  github[(GitHub)]
  control["Control plane: Meridian, Torii"]
  builder["Builder: kaji build, buildkitd, registry"]
  nodes["Nodes: kaji node, Torii, services"]
  agents["meridian-agent on every server"]

  browser -- HTTPS --> control
  github -- "push webhook" --> control
  control -- "poll heads every 60 s, fetch tarballs" --> github
  builder -- "claim builds, stream logs, finish" --> control
  nodes -- "desired state, reports" --> control
  agents -- "snapshots and /cable" --> control
  nodes -- "pull images over the mesh" --> builder
```

The control plane never opens a connection to another server. The only outbound calls it makes are to GitHub.

## The database is the record

There is no infra repository and no config file. A project holds services. A service's settings are one JSON document (`services.settings`), with a staged draft beside it (`services.draft`). Its variables are sealed with the vault (`MERIDIAN_SECRETS_KEY`, AAD `service/<id>/deployment`). A deployment snapshots the image, the settings and the sealed variables, so it never changes and a rollback is exact.

`server/internal/service` holds the settings type, its defaults (`PORT` 8080, restart `on-failure` with 10 retries, auto-deploy on) and validation, `NeedsBuild`, sealing, and `Env`, which lays Meridian's own `PORT`, `MERIDIAN_SERVICE_NAME`, `MERIDIAN_PROJECT_NAME` and `MERIDIAN_PUBLIC_DOMAIN` over the user's variables.

## A deployment's life

```mermaid
stateDiagram-v2
  [*] --> queued: push, Deploy, new service
  [*] --> deploying: image service, rollback, redeploy
  queued --> building: a builder claims it
  queued --> cancelled: Cancel, or a newer commit
  building --> deploying: the image is pushed
  building --> failed
  building --> cancelled
  deploying --> active: the node reports succeeded
  deploying --> failed: the node reports failed
  active --> removed: a newer deployment is active
```

1. **Queue** (`server/internal/deployments`). A push (webhook or poll), **Deploy** on staged changes, **Redeploy**, **Rollback** or a new service makes a deployment with a snapshot of the settings and sealed variables. A repo source is `queued`. An image source, a redeploy and a rollback are `deploying`. Queueing cancels any other `queued` deployment of the service, so the newest commit wins.
2. **Build** (`server/internal/buildjobs`, `kaji/internal/build`). `kaji build` claims the oldest `queued` deployment every 3 seconds, one at a time. It fetches the source through `GET /agent/builds/{id}/source`, which streams GitHub's tarball, so the builder never holds a GitHub token. With a `Dockerfile` in the root directory it runs `buildctl` with the Dockerfile front end; otherwise `railpack prepare` and `buildctl` with Railpack's gateway front end. It pushes `<builder mesh IP>:5000/<project id>-<service id>:d<deployment id>`, and finishes with the digest. Logs stream every second, capped at the last 1 MiB, fanned out to `/live` as `build:<id>`. A `409` on the log endpoint means cancelled, and kills the build's process group.
3. **Place** (`server/internal/placement`). When a deployment enters `deploying`, the service keeps its server if that server is live, not deleted and still a node. Otherwise it goes to the live node with the most free memory from its last snapshot, lowest ID on a tie, and gets its domain.
4. **Run** (`server/internal/desired`, `kaji/internal/node`). `GET /agent/desired` gives a node its mesh, its units and the keys to remove. A unit is `svc-<service>-0`: image, command, env, port, domains, health path, restart policy and a fingerprint. `kaji node` turns each unit into an in-memory `appconfig.Config` and calls `deploy.RunHost`, so Torii's health switch, locks and pruning are Kaji's own.
5. **Report.** `succeeded` moves the deployment to `active` and the previous one to `removed`; `failed` moves it to `failed` with the error. The previous active deployment keeps serving in every failure.

A rollback also writes the old settings and variables back to the service, clears the draft and sets `auto_deploy_paused_at`, so the webhook and the poll skip the service until someone turns auto-deploy back on.

## Staged changes

`PATCH /api/services/{id}/draft` validates and stores a draft. `POST /api/services/{id}/apply` promotes it: when `NeedsBuild` holds (source, build or start command changed), or variables changed on a repo service, it queues a build of `last_head`; otherwise it redeploys the active image with the new settings. The page's banner counts draft fields, plus "variables" when `variables_changed_at` is after the active deployment.

## GitHub

`server/internal/github` makes the App with GitHub's manifest flow (`GET /api/github` returns the manifest the Settings form posts to GitHub, then `GET /github/callback`) and keeps its ID, key, webhook secret and slug sealed in `global_secrets`. `server/internal/githost` is the only code that calls GitHub's API. Pushes arrive two ways: `POST /github/webhook`, checked with `X-Hub-Signature-256`, and `github.Poll` every 60 seconds over each service with auto-deploy on and not paused. Both compare the head with `services.last_head`, so one push queues once. `[skip ci]` in the head message updates `last_head` and queues nothing.

## Servers, joining and the mesh

`install.sh` sets up each server. The control role generates the keys and a self-signed certificate for the public IP, and its SHA-256 public-key pin becomes `MERIDIAN_PIN`. Every role then joins: `POST /agent/join` (`server/internal/join`) takes a single-use join token (1 hour), allocates the lowest free mesh index (`10.210.<n/256>.<n%256>`) and, for a node, a node index (`10.211.<k>.0/24`), stores the server's WireGuard public key, and returns a per-server agent token. Join tokens and agent tokens are stored as SHA-256 digests.

Desired state carries `Mesh`: the server's address, its subnet and every other live server as a peer. `kaji/mesh` applies it to `wg0`, kernel WireGuard when it can create the link and `wireguard-go` on `/dev/net/tun` otherwise, with routes and `DOCKER-USER` accept rules for `10.211.0.0/16`. The registry binds to the builder's mesh address, plain HTTP; every node's Docker lists `10.210.0.0/16` as insecure registries.

`kaji/pin` (and its copy in `agent/pin.go`) is the pinned HTTP client: with a pin it accepts only a leaf whose SPKI SHA-256 matches. Torii's `--fallback-cert` serves the self-signed certificate to a hello with no SNI, an IP or an unmanaged host.

Deleting a server sets `deleted_at` and revokes its tokens; its peers drop it, and its services are placed elsewhere at their next deploy.

## What does run comes from the agents

1. Every 15 seconds, give or take 20%, each agent POSTs a snapshot to `/agent/snapshots`: the containers with Kaji's labels, with their state, health and version, plus labels and the machine ID.
2. The endpoint checks the token's digest, refuses a body over 1 MiB, validates the snapshot, queues it and returns `202`. Past 4,000 queued, it answers `429`.
3. One goroutine applies the queue (`server/internal/ingest`): it finds the server, upserts its placements, deletes the ones that have gone, and touches `last_seen_at`.
4. If anything changed, the live hub tells open pages to refresh.

The agent also holds a WebSocket to `/cable`. Meridian sends watch and tail leases down it while someone has a server page, logs or traffic open; the agent sends stats frames and log batches back, and the live hub (`server/internal/live`) passes them to browsers on `/live`, storing nothing. See [Agent protocol](../docs/reference/agent-protocol.mdx).

## Drift

Drift is computed when it is read, never stored (`server/internal/fleet`). The board's rows are services, by `services.server_id`; a cell compares the active deployment's tag with the agent's `placements.version` for container `svc-<id>`. The states and their order are in [Drift](../docs/concepts/drift.mdx).

## Background work

There is no job queue. The Go server does its background work in its own process.

| What | When | Where |
| --- | --- | --- |
| Poll branch heads | Every 60 seconds | `server/internal/github`, from `server/internal/scheduler` |
| Requeue builds left `building` with no log for 2 minutes | At startup | `server/internal/buildjobs` |
| Expired sessions deleted | Every hour | `server/internal/scheduler` |
| Snapshots applied | As they arrive, one at a time | `server/internal/ingest` |
| Pages told to refresh | When something changed | `server/internal/live` |
| The Next.js server | Started with the Go server, restarted if it stops | `server/internal/web` |

## Domain model

The schema is `server/internal/store/migrations/0001_schema.sql`. Queries are SQL in `server/internal/store/queries/`, turned into Go by sqlc. There is no upgrade path from v0.x.

| Table | What it is |
| --- | --- |
| `users`, `sessions` | The one account, made at first run, and its signed-in browsers. |
| `accounts` | The single row of install-wide settings: where Meridian runs. |
| `projects` | A name that groups services. |
| `services` | A project's service: `settings`, `draft`, its server, its domain, `auto_deploy_paused_at`, `variables_changed_at` and `last_head`. |
| `variables` | One sealed value per name per service. |
| `deployments` | The immutable record of one deploy: kind, commit, image, settings snapshot, sealed variables, status, error, build log and server. |
| `servers` | One machine: roles, public IP, mesh and node indexes, WireGuard public key, labels, location, last seen, `deleted_at`. |
| `join_tokens`, `agent_tokens` | Digests of the one-time join tokens and the per-server tokens. |
| `placements` | A container an agent says runs on a server. |
| `unit_reports` | What each node last reported for each unit, with its deployment. |
| `global_secrets` | Sealed install-wide secrets: the GitHub App's credentials. |
| `events` | The audit trail. Never a value. |

## Code map

| Path | What it is |
| --- | --- |
| `install.sh` | The installer for every role. |
| `server/api/openapi.yaml` | The API contract. The Go handlers and the web app's types are generated from it. |
| `server/cmd/meridian` | The binary: the server, `setup-code`, `join-token` and `agent-token`. |
| `server/internal/api` | The HTTP surface: middleware, the API handlers, `/cable` and `/live`. |
| `server/internal/service`, `deployments`, `placement`, `desired` | Settings and variables; queueing, apply and rollback; where a service runs; what a node should run. |
| `server/internal/buildjobs`, `github`, `githost`, `join` | The builder's endpoints; the App, webhook and poll; GitHub's API; joining and the mesh. |
| `server/internal/store` | SQLite: the schema, sqlc queries and column types. |
| `web/app` | The Next.js pages: a server `page.tsx` for each, rendering a client view that reads and changes the API from the browser. |
| `agent/` | `meridian-agent`. |
| `kaji/` | `kaji node`, `kaji build`, `kaji/mesh`, `kaji/pin`, and the deploy engine they share. |
| `torii/` | Torii, the proxy on each node and the control plane. |
