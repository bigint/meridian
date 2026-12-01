# Architecture

Meridian is one container: a Go server, the Next.js app it runs, and a small Ruby parser for Kamal configs. It reads Kamal configs from Git, and it reads running containers from a small agent on each server. It writes only to Git. The CI provider runs Kamal, and nothing else does.

The Go server is what the world talks to. It serves the JSON API under `/api/`, the agents' `/agent/snapshots` and `/cable`, the browsers' `/live`, and `/up`, and passes every other request to the Next.js server it starts as a child on `127.0.0.1:3001`. The pages are React server components that call the API on each request; Next.js holds no state and no secrets. SQLite is the only database, with one writer.

```mermaid
flowchart TB
  browser([Browser])
  meridian["Meridian: the Go server, Next.js and SQLite in one container"]
  github[("GitHub: infra repository")]
  ci["GitHub Actions: meridian-deploy.yml runs Kamal"]
  servers["Servers: kamal-proxy, apps and meridian-agent"]

  browser -- HTTPS --> meridian
  meridian -- "commits, pull requests, sealed secrets" --> github
  meridian -- "polls every 30 seconds" --> github
  github -- "a version file changed" --> ci
  ci -- "kamal deploy over SSH" --> servers
  servers -- "agent snapshots and /cable, outbound only" --> meridian
```

Meridian never opens a connection to a server. The agent reads Docker read-only and connects out to Meridian. CI connects to the servers over SSH. Meridian learns of pushes and CI runs by polling GitHub every 30 seconds. GitHub never calls Meridian, so Meridian needs no public address for GitHub.

## What should run comes from Git

A sync reads one project's infra repository and records which app should run where, at which version.

```mermaid
sequenceDiagram
  participant T as Trigger
  participant M as Meridian
  participant G as GitHub
  participant P as kamal-parse
  T->>M: reconcile or Sync now
  M->>G: branch head, with ETag
  G-->>M: 304 if unchanged
  M->>G: tree, then new blobs only
  M->>P: configs, empty environment
  P-->>M: parsed configs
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
4. The files are written to a temporary directory, and `parser/kamal-parse` parses them in a separate Ruby process, run as its own user, `meridian-parse` (`server/internal/kamalconfig`). The process gets an empty environment (only Bundler's paths, `PATH`, `HOME` and `LANG`), the temporary directory as its working directory, and 60 seconds. Its whole process group is killed when it ends or times out, and everything it left behind is deleted. The script calls `Kamal::Configuration`, the same code that `kamal deploy` runs, so Meridian sees what Kamal sees: ERB, aliases, destinations, roles and accessories. Kamal configs evaluate ERB, and ERB is arbitrary Ruby from the infra repository, so that Ruby must not see Meridian's credentials.
5. For each app whose config, destination file or version file changed, the sync reads its releases: the last 20 commits to its version file. What the file held at each new commit is read for every app at once, through GraphQL, 100 files to a request. Without a version file, a release is a commit to the destination file, or to the config when there is no destination, named by its short SHA. Meridian never reads `.kamal/secrets` files. Secret names come from the configs' `env.secret` and `registry.password`.
6. Every GitHub read happens before the database transaction, which only writes. SQLite has one writer, and a write lock held across hundreds of API calls would stall every snapshot and sign-in. The transaction upserts these records:
   - `App`: one per config and destination.
   - `Server`: found by hostname, or created as a placeholder until an agent claims it.
   - `Assignment`: one per app, server and role.
   - `Release`: one per commit found in step 5.
   - `SecretName`: one per secret name, with the apps that read it.
7. Parse errors are stored on the project with file, line and message. A config that fails to parse keeps its app as the last good parse left it, with its deploys and releases. Only an app whose config is gone from Git is removed. If the parser itself times out or crashes, nothing is parsed, so every app is kept and the error is stored on the project.
8. A GitHub error stops the sync and is kept on the project as `sync_error`. A sync that reads both the head and the workflow runs sets `checked_at` and clears the error. A project whose `checked_at` is more than two minutes old is unsynced: **Needs attention** lists it first, whether GitHub failed or the sync never ran. Once GitHub says too many requests, the adapter sends nothing more with that installation or token until the time GitHub gave. See [decisions 52 and 53](decisions.md#52-a-failed-read-of-github-belongs-to-the-project-not-the-job).

## What does run comes from the agents

1. Every 15 seconds, give or take 20%, each agent POSTs a snapshot to `/agent/snapshots`. A snapshot lists the containers with Kamal labels, with their state, health and version, plus the server's labels and its machine ID.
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
  CI->>S: kamal deploy --version v42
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
- **Per-server progress** comes from the agents, not from CI. Kamal deploys every host in one CI job, so a server is done when its agent reports the target version running there.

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
| `App` | One Kamal config and destination. It holds the service, config path, kind, hostnames, roles, accessories, secret names and source repository. |
| `Server` | One machine, unique by the `machine_id` its agent reports, and by hostname before that. It holds labels, location, agent version, interval and last-seen time. |
| `Assignment` | An app that Git says should run on a server, in a given role. |
| `Placement` | A container that an agent says is running on a server. The row is upserted, never appended. |
| `Release` | One commit that changed what an app should run. It holds version, SHA, author, time and message. |
| `Deploy` | One CI run for one app: a deploy, rollback or redeploy, with its status. |
| `SecretName` | The name of a secret and the apps that reference it. **It never holds a value.** |
| `AgentToken` | A bearer token, stored only as a SHA-256 digest, either bound to one server or a fleet token. |
| `Event` | The audit trail of everything Meridian did, and who did it. |

Some of what Meridian shows has no table. The board, drift and the world map are computed from the tables (`server/internal/fleet`). Tunnels and accessories are read from configs and placements (`server/internal/tunnels`). Deploys, rollbacks and proposals are in `server/internal/actions`. `server/internal/kamalconfig` runs the parser, and `server/internal/githost` is the only code that talks to GitHub.

## Code map

| Path | What it is |
| --- | --- |
| `server/api/openapi.yaml` | The API contract. The Go handlers and the web app's types are generated from it. |
| `server/cmd/meridian` | The binary: the server, `setup-code`, `parse-check` and `agent-token`. |
| `server/internal/api` | The HTTP surface: middleware, the API handlers, `/cable` and `/live`. |
| `server/internal/store` | SQLite: the schema, migrations, sqlc queries and the column types. |
| `web/app` | The Next.js pages, with server actions for forms. |
| `web/components`, `web/lib` | Shared pieces, the API client and the live clients. |
| `parser/` | The Kamal config parser and its own Gemfile. |
| `agent/` | `meridian-agent`. |

## Kamal and kamal-proxy findings

Meridian pins **kamal 2.12.0** and has been checked against **kamal-proxy 0.10.3**. In the links below, K is `https://github.com/basecamp/kamal/blob/v2.12.0/` and P is `https://github.com/basecamp/kamal-proxy/blob/v0.10.3/`.

### Labels and container names

- **Default labels.** App containers get the labels `service`, `role` and `destination` ([K lib/kamal/configuration/role.rb#L212-L214](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration/role.rb#L212-L214)). Custom `labels:` set at the top level and then on the role are merged on top ([#L54-L60](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration/role.rb#L54-L60), [#L232-L237](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration/role.rb#L232-L237)). Role and accessory labels may not use the reserved names ([K validator.rb#L222-L232](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration/validator.rb#L222-L232)).
- **No destination.** Kamal then emits a bare `--label destination` ([K utils.rb#L9-L21](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/utils.rb#L9-L21)), which Docker stores as `destination=""`.
- **Container name.** The name is `[service, role, destination].compact.join("-")` followed by `-<version>` ([role.rb#L124-L130](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration/role.rb#L124-L130)).
- **Version.** There is no version label. Kamal reads the version back by stripping the prefix from the name ([K commands/app.rb#L107-L110](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/commands/app.rb#L107-L110)), and the agent does the same.
- **Accessories.** They are named and labelled `service=<service>-<accessory>` ([K accessory.rb#L26-L28](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration/accessory.rb#L26-L28)).
- **The proxy.** The proxy container is named `kamal-proxy` and carries no Kamal labels ([K commands/proxy.rb#L10-L25](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/commands/proxy.rb#L10-L25)). The agent recognises it by name.

### kamal-proxy routes, read-only

- **The state file.** kamal-proxy writes its services to `$HOME/.config/kamal-proxy/kamal-proxy.state` ([P internal/server/config.go#L34-L65](https://github.com/basecamp/kamal-proxy/blob/v0.10.3/internal/server/config.go#L34-L65)). The file is a JSON array of `{name, options: {hosts, path_prefixes, tls_enabled, …}, active_targets, …}` ([P service.go#L325-L340](https://github.com/basecamp/kamal-proxy/blob/v0.10.3/internal/server/service.go#L325-L340)). Older versions wrote `hosts` and `active_target` at the top level ([#L410-L422](https://github.com/basecamp/kamal-proxy/blob/v0.10.3/internal/server/service.go#L410-L422)).
- **Where it lives.** Kamal mounts that directory from the **named volume `kamal-proxy-config`** ([K commands/proxy.rb#L18](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/commands/proxy.rb#L18)). The directory has mode 0700.
- **Partial writes.** The file is rewritten in place, not atomically ([P router.go#L407-L429](https://github.com/basecamp/kamal-proxy/blob/v0.10.3/internal/server/router.go#L407-L429)), so a reader can see half a file.
- **Other ways to list routes.** `kamal-proxy list` uses a unix socket inside the container ([P cmd/list.go](https://github.com/basecamp/kamal-proxy/blob/v0.10.3/internal/cmd/list.go#L20-L60)), so reaching it requires `docker exec`. kamal-proxy has no HTTP endpoint that lists routes.
- **Conclusion.** Route reporting is possible read-only, by mounting `kamal-proxy-config` read-only into an agent running as root so it can read the 0700 directory. The agent did this until Meridian found it never used the routes. See [decision 35](decisions.md#35-agents-no-longer-report-kamal-proxy-routes).

### Destination files

- **Overlay file.** `-c path/foo.yml -d staging` loads `path/foo.staging.yml` ([K configuration.rb#L49-L51](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration.rb#L49-L51)). Each file is rendered with ERB, loaded as YAML and deep-merged over the base ([#L28-L47](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration.rb#L28-L47)). An overlay may override any key, `service` included.
- **Secrets.** Kamal reads them from `.kamal/secrets-common`, then from `.kamal/secrets`, or `.kamal/secrets.<dest>` with a destination, resolved against the **working directory** rather than the config's own directory ([K secrets.rb#L37-L45](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/secrets.rb#L37-L45)). A missing file is not an error. Meridian never fetches these files, so the parser sees none.

### Parsing without SSH, secrets or git

- **The call.** `Kamal::Configuration.create_from(config_file: Pathname, destination:, version:)` ([K configuration.rb#L20-L26](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration.rb#L20-L26)) reads secrets lazily.
- **Version.** Passing a version stops Kamal from shelling out to git ([#L450-L460](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration.rb#L450-L460)). Meridian passes `"0"`.
- **Errors.**
  - Invalid configs raise `Kamal::ConfigurationError`, whose message carries a key path such as `servers/web/hosts`, but no line number ([K validator.rb#L183-L198](https://github.com/basecamp/kamal/blob/v2.12.0/lib/kamal/configuration/validator.rb#L183-L198)).
  - Bad YAML raises `Psych::SyntaxError`, which does carry a line.
  - Meridian maps key paths to lines itself, from the YAML node tree.
