# Meridian in Go and Next.js: design

Status: draft, waiting for the maintainer's approval. Written 2026-12-01.

## Intent

Rebuild Meridian's Rails application as a Go server and a Next.js frontend. It must behave the same, keep the same data, and install the same way.

The reason is the maintainer's, not a fault in Rails: they want Meridian built in Go and Next.js, the stack they want to work in professionally. That shapes the design. Where two options are close, pick the one a Go or Next.js team would recognise as mainstream over the one that is cleverer or smaller.

## Goals

- **Parity.** Every page and action in `config/routes.rb` exists and behaves as it does today. Every rule in `contributing/architecture.md` and decisions 1 to 54 still holds, unless this document reverses it by name.
- **Upgrade by changing the image tag.** An install on the last Rails release keeps its volume, its database file, its environment variables and its agents. An older install upgrades to that release first.
- **One image, one container, port 80.** The `docker run` line in the README and Meridian's own `config/deploy.yml` keep working.
- **The agent is not touched.** `agent/` and its wire protocol stay exactly as they are, so a v0.1.8 agent works with the new server.
- **`main` stays releasable.** The Rails app keeps working on `main` until the new code reaches parity.

## Non-goals

- New features or a new look. The interface stays the Inspector design in `contributing/design.md`.
- More than one user, a database other than SQLite, or more than one server process.
- The jobs dashboard at `/jobs`. There is no job queue to show.
- A Go reimplementation of Kamal's config parsing.
- The Rails credentials fallback for the GitHub variables. Environment variables only.

## Anti-goals

These would make the rewrite a failure even if it runs:

- Meridian reads a config differently from `kamal deploy`.
- A secret value is stored, logged, or kept in memory longer than the request that carries it. This includes Next.js server logs and server action payloads.
- The Next.js server talks to SQLite, GitHub or an agent directly. Only the Go server does.
- An install needs a second container, Docker Compose, or a new required environment variable.
- Principles 1 to 6 in the README weaken. Only principle 7 changes.

## Constraints

- **Kamal is Ruby, and ERB in a config is arbitrary Ruby.** A Ruby runtime stays in the image for `bin/kamal-parse` alone. It still runs as the `meridian-parse` user through `sudo`, with an empty environment, a temporary directory and a 60-second limit (decisions 1, 2, 3, 16 and 48).
- **SQLite has one writer.** Every GitHub read happens before the write transaction, as today.
- **Scale.** 500 servers and 200 apps. The board runs the same number of queries for 500 servers as for 40.
- **Strict Content Security Policy.** No inline `style` attribute, and scripts only from the same origin or with a nonce.
- **Agents in the field speak ActionCable's JSON protocol** on `/cable`, and POST snapshots to `/agent/snapshots`. `docs/reference/agent-protocol.mdx` is the contract.
- **Rails wrote the existing database.** Datetimes are UTC text as `YYYY-MM-DD HH:MM:SS.ffffff`, booleans are `0` and `1`, and JSON columns are JSON text. The Go server must read and write the same forms.

## Approaches

Three were considered.

1. **Full rewrite: a Go API server and a Next.js App Router frontend running on Node.** The most Go and Next.js, including server components and server actions. Costs: the image carries Go, Node and a small Ruby; principle 7 and several decisions are rewritten.
2. **Go backend with Next.js as a static export inside the Go binary.** No Node at runtime and a smaller image, but Next.js is then only a client-side app, without the server features.
3. **Leave Meridian on Rails and build the next project in Go and Next.js.** No risk to Meridian, and no Next.js here.

The maintainer picked **1**, because the point is the stack itself, and 2 and 3 give up most of it.

Everything below this line is the designer's call unless it says the maintainer decided it.

## Design

### Repository layout

```
agent/       unchanged
server/      Go module: the Meridian server
web/         the Next.js app
parser/      kamal-parse and a Gemfile that holds only kamal
templates/   unchanged
docs/ lab/ contributing/
```

`server/` is its own Go module, apart from `agent/`. The agent keeps its rule of standard library only; the server may take dependencies.

### One container, two processes

The Go binary, `meridian`, is what the container runs, and it listens on port 80. It replaces Thruster and Puma. `tini` is PID 1 in front of it, with the binary as its only child, so that a process orphaned by the parser or the web server is reaped.

On boot it:

1. Runs database migrations.
2. Starts the Next.js standalone server as a child process on `127.0.0.1:3001`, and restarts it if it dies.
3. Answers `/up` only once both are ready.

It routes requests itself:

| Path | Goes to |
| --- | --- |
| `/agent/snapshots`, `/cable` | Go: agents |
| `/api/*` | Go: the JSON API |
| `/live` | Go: the browsers' WebSocket |
| `/up` | Go |
| everything else | reverse proxy to Next.js |

Go checks the `Host` header against `MERIDIAN_URL`, and forces HTTPS and sends HSTS when that URL is `https://`. Next.js compresses the pages it serves; Go passes them through. Next.js sets the Content Security Policy in its middleware, because it owns the per-request script nonce.

The Next.js server runs as its own user, `meridian-web`, started through `sudo` the way the parser is (decision 48). Its environment holds only what it needs: its port and the API's loopback address; the internal token below arrives on the child's stdin. So it cannot read the database, `SECRET_KEY_BASE` or the GitHub App's key, and no npm dependency can either. Go can't signal a process that belongs to another user, so it holds the child's stdin and closes it to stop the child, which exits when its stdin ends.

Go passes the child a random token made at boot, in `MERIDIAN_INTERNAL_TOKEN`. Next.js sends it on every server-side call to the API. It proves a call came from the Next.js server and nothing more. Who the user is always comes from the session cookie, which Next.js forwards.

### The Go server

Standard library first: `net/http` with `ServeMux` patterns, `log/slog`, `context` for cancellation. Packages under `server/internal/`:

| Package | Does | Replaces |
| --- | --- | --- |
| `config` | Reads the environment, refuses to start without `MERIDIAN_URL` | Rails config |
| `store` | SQLite through `modernc.org/sqlite` (pure Go, so builds for both architectures need no C compiler), queries generated by `sqlc`, one write connection and a pool of readers, WAL mode | Active Record |
| `githost` | The Git host interface and its GitHub implementation: `go-github`, `ghinstallation` for the App, a token mode, `GITHUB_API_URL`, ETags on every read, GraphQL batches of 100 version files, and the hold on an installation after a rate limit | `GitHost`, Octokit |
| `kamalconfig` | Runs `parser/kamal-parse` in its clean subprocess and returns the parsed configs or the located errors | `KamalConfig` |
| `sync` | A project's sync: tree, changed blobs, parse, releases, workflow runs, one write transaction | `Project::Syncable`, `Changes`, `WorkflowRuns`, `App::Releases` |
| `scheduler` | Three tickers: reconcile every 30 seconds, silent agents every minute, expired sessions every hour. One sync at a time per repository; a poll is dropped when one is running or waiting | Solid Queue, `config/recurring.yml` |
| `ingest` | Validates a snapshot, applies the rate limits, answers `202`, and applies it from a bounded in-memory queue | `Snapshot`, `SnapshotIngestJob` |
| `board` | The board, the map, drift computed on read, and the refresh throttle with its trailing refresh | `Board`, `Drift`, `WorldMap` |
| `actions` | Deploy, rollback, redeploy, new app, the CI workflow, tunnels, sealed secrets | `App::Deployable`, `AppDraft`, `Tunnel`, `SecretName` |
| `live` | The hub: agent sockets, leases, relays to browsers, grants | ActionCable, the channels, `LiveStats`, `LiveLogs`, `LiveTraffic`, `LiveGrant` |
| `auth` | Sign-in, sessions, first run, the setup code | `Authentication`, `User`, `Session` |
| `api` | The HTTP handlers | the controllers |

Points that are easy to get wrong:

- **No job queue.** What Solid Queue, Solid Cache and Solid Cable did is done in memory: tickers, a mutex per repository, token buckets, lease maps. Nothing a restart loses matters, because agents report again within 15 seconds and syncs run again within 30. So Meridian has one database file, not four.
- **Blob and ETag caches** are in memory with a size limit. After a restart the next changed head fetches its blobs again.
- **The agent's socket.** `/cable` speaks the part of ActionCable's `actioncable-v1-json` protocol the agent uses: `welcome`, `ping`, `subscribe` with its confirmation or rejection, and `message`. Its limits stay: one stats frame per half second, 100 log frames a second, the token rechecked every minute, and a revoked token hung up at once.
- **Browsers' socket.** `/live` is a plain WebSocket with small JSON messages, since the browser code is rewritten anyway. It carries page refresh signals, stats, logs and traffic. A browser page still renews its lease every 10 seconds, and the 75-second rule stays (decision 31).
- **Grants** for logs and traffic are HMAC-signed tokens bound to the user and the subject, good for 12 hours.
- **Sessions.** The `sessions` table stays. The cookie is the session ID signed with a key derived from `SECRET_KEY_BASE` by HKDF, `HttpOnly` and `SameSite=Lax`. Rails' cookies don't verify under the new key, so everyone signs in once after upgrading. Password digests are bcrypt and carry over.
- **Cross-site requests.** A request that changes something must carry either the internal token (from Next.js) or an `Origin` that matches `MERIDIAN_URL`.
- **The setup code** is derived from `SECRET_KEY_BASE` by HKDF, logged at boot while there is no user, and printed by `meridian setup-code`.
- **Secrets** are sealed with `golang.org/x/crypto/nacl/box`, so libsodium leaves the image. The value goes from the request to GitHub and is never assigned to anything that outlives the request.
- **Templates** keep their `%{name}` placeholders and plain substitution.

### The API contract

One OpenAPI document, `server/api/openapi.yaml`, is the contract between the two halves. `oapi-codegen` generates the Go types and server interface from it. `openapi-typescript` generates the TypeScript types, used through `openapi-fetch`. CI fails when the generated files are out of date.

The API returns data, not sentences. For example, the board's **Needs attention** list is items with a kind, an app and a server, and the frontend writes the sentence.

### The Next.js app

- Next.js on the App Router, TypeScript in strict mode, `output: "standalone"`, `pnpm`. Pin the current stable release when work starts.
- **Pages are server components.** They fetch from the Go API over loopback with `cache: "no-store"`. Nothing is cached, because every page shows live state.
- **Changes are server actions** that call the Go API, then revalidate or redirect. Forms work without JavaScript.
- **Live pages are client components.**
  - A `useLiveRefresh(keys)` hook listens on `/live` and calls `router.refresh()`. It replaces Turbo's morphing refresh on the board, the map, an app and a server.
  - The stats, logs and traffic viewers are ports of `live_stats_controller.js` and `logs_controller.js`.
  - The modules in `app/javascript/logs/` become TypeScript modules with unit tests.
- **Styles are the existing CSS files,** moved over as global CSS with the same layers and class names, so the look doesn't change. No Tailwind and no component library.
- **Icons** come from `lucide-react`, behind one map from a meaning to an icon, as `IconsHelper::ICONS` does today. `vendor/lucide` and `bin/icons` go.
- **Theme and sidebar** stay cookies that the root layout reads on the server, so the first byte is right (decisions 27 and 29).
- **Code highlighting** must emit classes, never inline styles, because of the Content Security Policy.
- **No state library** and no client-side data-fetching library.

### Routes

Each Rails route keeps its URL. Each gets a page or a server action, and an API endpoint behind it.

| Area | URLs |
| --- | --- |
| Board, map, search | `/`, `/board`, `/map`, `/jump` |
| Apps | `/apps`, `/apps/new`, `/apps/:id`, its deploys, rollbacks, redeploy, `log` and `traffic` |
| Servers and containers | `/servers`, `/servers/:id`, `/placements/:id/log` |
| Fleet traffic, activity | `/traffic`, `/events` |
| Secrets | `/secrets` |
| Tunnels | `/tunnels`, `/tunnels/setup`, `/tunnels/connectors/edit` |
| Agents | `/agents` |
| Projects | `/projects` and each project's page, sync and workflow |
| Account | `/session/new`, `/first_run`, `/settings` |

### Data and upgrade

- The database stays `production.sqlite3` in the volume mounted at `/rails/storage`. The path is `MERIDIAN_DATA_DIR`, which defaults to that in the image, so no install has to set it.
- The schema stays the 13 tables in `db/schema.rb`. Migrations are embedded SQL files, and the first one creates that schema in an empty database.
- **An existing database must come from the last Rails release.** Before cutover, one more Rails release ships with every migration on `main`, including the unreleased `AddSyncStateToProjects`. On boot the Go server reads Rails' `schema_migrations` table. If the newest version there is that release's, it adopts the database as it is. If it is older, it refuses to start and names the release to upgrade to first. So no Rails data migration is ported to Go. Rails' bookkeeping tables are left alone.
- **A `job` role keeps starting.** Larger installs run a second container with `cmd: bin/jobs` (`docs/operate/scaling.mdx`). The image keeps a `bin/jobs` that logs that the role is no longer needed and then idles, so a tag bump doesn't fail their deploy. It must never start a second server: two schedulers and two hubs on one database would break the in-memory design.
- The cache, queue and cable database files are no longer read. Boot doesn't delete them; the upgrade notes say they can be removed.
- Unchanged variables: `SECRET_KEY_BASE`, `MERIDIAN_URL`, `MERIDIAN_PARSE_USER` and the `GITHUB_*` set.
- `MERIDIAN_LOG_LEVEL` replaces `RAILS_LOG_LEVEL`, which is still read for one release.
- Removed: `SOLID_QUEUE_IN_PUMA`, `RAILS_MAX_THREADS`, the `job` role and the `console` alias in `config/deploy.yml`.

### The image

Three build stages (the Go binary, the Next.js standalone output, the `kamal` gem) and one final stage on Debian slim with the Ruby and Node runtimes. The `rails` user keeps UID 1000, so files in existing volumes keep their owner. The `meridian-parse` user and its `sudoers` line stay, and `meridian-web` joins them with a line of its own that allows only the Node server. `VERSION` still becomes `MERIDIAN_VERSION`. Both architectures are built.

### Tests

- **Go.** Table tests per package. `test/fixtures/files/infra/` moves to `server/testdata/` and is served by an `httptest` fake of the GitHub API, so a sync runs the real client and the real `kamal-parse`. The 500-server fleet builder and the board's query-count test are ported, and so is the test that a secret value is never stored or logged.
- **The agent against the server.** One integration test starts the real agent binary against the Go server and checks snapshots, a watch lease and a stats frame.
- **Frontend.** Vitest for the log modules. A small Playwright suite covers sign-in, the board, a deploy, a new app and the log viewer, against the Go server with the fake GitHub. This reverses the "never a browser" rule, because nothing else tests a server component page end to end.
- **Docs.** The docs test is ported to Go: every page is in `docs.json`, and every environment variable the code reads is on the Environment page.
- **Parity list.** The plan carries a table that maps each Rails test file to the test that replaces it. A Rails test is deleted only at cutover.
- **`bin/ci`** becomes a shell script that runs, in order:
  - Go, for the server and the agent: `go vet`, `staticcheck`, `govulncheck`, `go test -race`.
  - A check that generated code is current.
  - Frontend: lint, type check, Vitest, `next build`, Playwright.

### Build order

Each phase ends with something that runs.

1. **Skeleton.** The Go server boots on an existing database, serves `/up`, signs in and runs first run. Next.js renders the shell: layout, sidebar, theme, sign-in. The image builds with both. The Content Security Policy is proven here, before any page depends on it.
2. **Git side.** The GitHub client, the parser runner, sync and the scheduler. The Projects pages.
3. **Agent side.** Snapshot ingest, drift, the board, apps, servers, the map, activity and search.
4. **Actions.** Deploy, rollback, redeploy, new app, the CI workflow, secrets and tunnels.
5. **Live.** `/cable` for agents, `/live` for browsers, then stats, logs and traffic.
6. **Cutover.** See below.

### Cutover

The work happens on a `go-nextjs` branch. On `main`, Rails takes fixes only, and each fix is ported.

At parity, and after the lab has run against the new image, one change:

- Removes the Rails app: `app/`, `config/` except `deploy.yml`, `db/`, `lib/`, `test/`, `vendor/`, `public/`, the root `Gemfile` and the Rails scripts in `bin/`.
- Ports the three Ruby scripts that other tools use (`docs_changelog.rb`, `world_map.rb`, `error_pages.rb`), or replaces them with a Next.js error page.
- Rewrites the docs that name Rails: principle 7 in the README, `CONTRIBUTING.md`, Development, Architecture, Design, Environment, Commands, Upgrading, Security and Backups.
- Adds decisions from 55 on, one for each reversal: Go and Next.js replace Rails (principle 7 and decision 28's "no build step"), in-memory state replaces the Solid adapters (decision 10), Meridian's own hub replaces ActionCable (decision 30), and browser tests are allowed.

It ships as `v0.2.0`, with an **Upgrading** section that says:

- Upgrade to the last Rails release first, if you aren't on it.
- Sign in again.
- Remove the `job` role, if you added one.
- The three old database files can be deleted.

The Security page gains the `meridian-web` user beside `meridian-parse`.

## What the maintainer decided

- A full rewrite to a Go backend and a Next.js frontend that runs on Node (approach 1).
- The reason: career value in that stack.

## Left to the builder

- Package internals, type names and the exact shape of each API endpoint, within the OpenAPI contract.
- The migration tool, the WebSocket library for the server, the highlighter, and the linter and formatter setup.
- How `/live` frames its messages.
- The order of work inside a phase.

## Risks

- **Strict Content Security Policy with Next.js** is the likeliest place for surprises, which is why phase 1 proves it.
- **Rails' datetime text format** in existing rows. A wrong format reads as stale servers and reordered releases. Test against a database written by the Rails app.
- **The ActionCable subset** has to match what v0.1.8 agents expect, byte for byte in the handshake. The agent integration test covers it.
- **Image size** grows with Node and Ruby both present.
- **Running the parser from Go** must keep every guard `KamalConfig` has: the process group kill, the `sudo` environment reset and the timeout backstop.
