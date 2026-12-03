# Meridian as a self-hosted Railway

Status: approved by the operator, 2026-12-03. Replaces the Git-driven model of [phase 1](2026-12-02-platform-phase-1-design.md) and [phase 2](2026-12-03-platform-phase-2-design.md), which is built and on `main` (builds over SSH, server roles, `hosts: ["*"]`).

## Why

Meridian is meant to feel like Railway: connect a GitHub repo, and it builds and runs. Today it is the opposite. Every app is Kaji YAML in an infra repository, a deploy is a commit to a version file, and a new app is a pull request. That is powerful for someone who knows Kamal and hostile to everyone else.

Meridian should be open source and easy to stand up: one command on Ubuntu, Debian or a Proxmox LXC container, then everything else happens in the UI.

## Who it is for

You and your team. One install serves one trusted group. Several people sign in with their own accounts (invites from Settings → People, everyone equal, no roles), so Activity names who did what now that Git no longer records it. This reverses decision 45. *(approved by the operator)* There is no sign-up, no tenant isolation, no sandboxing of builds, no quotas and no billing. Nothing in the schema should assume a single user, so teams and tenants can come later.

## The shape

```
                     ┌───────────────────────┐
  browser ─────────▶ │  control plane        │  Meridian (Go + Next.js + SQLite)
  GitHub ──webhook─▶ │  one server           │  holds all state, schedules, issues certs
                     └──────────┬────────────┘
             WireGuard mesh     │   (every server is a peer)
        ┌───────────────────────┼─────────────────────────┐
        ▼                       ▼                         ▼
 ┌──────────────┐      ┌──────────────┐          ┌──────────────┐
 │ builder      │      │ node 1       │   ...    │ node n       │
 │ BuildKit     │─push▶│ kaji node    │          │ kaji node    │
 │ Railpack     │ reg  │ Torii :80/443│          │ Torii        │
 │ registry     │◀pull─│ apps, DBs    │          │ apps, DBs    │
 └──────────────┘      └──────────────┘          └──────────────┘
```

- **Control plane:** one server. Manages everything, and runs no user code unless the same box is also a node.
- **Builder:** one server. Builds images and keeps the registry.
- **One box can hold all three roles** (`--role control,builder,node`) for a trial on a single VPS. Torii is then shared by Meridian and the apps, and no service deploy can take Meridian's own route down. *(approved by the operator)*
- **Nodes:** any number, brought by the team. They run every service and database, and serve public traffic.

## Goals

- `curl -fsSL <installer> | sh` on a fresh Ubuntu 22.04/24.04, Debian 12/13 or Proxmox LXC gives a working control plane and a URL to open.
- Adding a builder or a node is one line copied from **Settings → Servers**.
- New service → pick a GitHub repo and branch → it builds (Dockerfile, otherwise Railpack) and is live on a generated domain. No file to write.
- A push to the connected branch deploys, with build and deploy logs in the UI.
- One-click Postgres and Redis, reachable from other services over a private network that spans nodes, with variables like `${{Postgres.DATABASE_URL}}`.
- Every setting is in the UI and the database is the record.

## Non-goals (this design)

- Multi-tenancy, sign-up, billing, untrusted code.
- Isolation between a team's own projects on the private network.
- Environments and PR previews, wait for CI, watch paths, cron, serverless, TCP proxy, outbound IPv6, regions, config as code.
- More than one builder or more than one control plane; high availability of the control plane.
- Database backups (a known limit, first thing after this).
- Importing existing infra-repo apps. Installs start fresh.

## Anti-goals

- **A build that slows Meridian or a node.** Builds happen only on the builder.
- **A half-built or unhealthy release taking traffic.** A deploy switches traffic only after the image is pushed and the new container passes its health check.
- **A database on every node, or a stateful service moved between nodes behind the user's back.** A service with a volume stays on the node it was placed on until the user moves it.
- **Settings you can only change in a file.** If it matters, it is in the UI.
- **Secret values in logs, events or build output.**

## Constraints

- Go for everything Meridian runs (control plane, `kaji node`, `kaji build`, Torii); Next.js for the web app. SQLite stays the database.
- Nodes, the builder and agents reach out to the control plane; the control plane never opens connections to them except over the mesh for things listed below.
- Must work in an unprivileged-with-nesting Proxmox LXC, where kernel WireGuard may be missing.

## Approaches

1. **Our own control plane, builder and node agents with a Meridian-managed WireGuard mesh (chosen).** Control plane schedules and issues desired state; a `kaji build` agent on the builder runs BuildKit and Railpack and a registry; `kaji node` on each node runs containers, joins the mesh and serves internal DNS; Torii on each node takes public traffic. Every piece is Go we own. Costs: we write the mesh, DNS and scheduler.
2. **Builds on a node instead of a builder server.** Smaller install, but a build competes with that node's services and every node needs BuildKit. Set aside; the operator wants a dedicated builder.
3. **Docker Swarm or k3s for scheduling and networking.** Gives overlay networks, DNS, replicas and restarts for free, but hands the deploy path to someone else's orchestrator, is heavy in LXC, and Swarm is in maintenance mode. Set aside.

On the builder: Railpack is a front end that produces a build plan for BuildKit, so it is not an alternative to BuildKit. A repo with a `Dockerfile` in its root directory builds with BuildKit's Dockerfile front end; otherwise Railpack detects the language.

The operator chose: database is the record, replacing the infra repo and `ci` mode entirely (B); for one team; start fresh; databases included; control plane, builder and nodes as separate roles.

## Decisions

Decisions marked *(designer's call)* were not put to the operator. Check them while reading.

### Product model

1. **Project → services.** A project groups services. A service is one of: **repo** (GitHub repo + branch), **image** (a public or registry image), or **database** (Postgres or Redis from a template). There is one environment per project for now. *(designer's call)*
2. **Service settings**, all in the UI:
   - Source: repo, branch, root directory, auto-deploy on push (default on).
   - Build: builder (auto: Dockerfile if present, else Railpack), custom build command, custom start command.
   - Variables: key/value, including references `${{Service.NAME}}` to another service's variable in the same project, resolved at deploy time.
   - Networking: generated domain, custom domains, the port the app listens on (auto-detected from `PORT` convention: Meridian sets `PORT` and routes to it unless the user overrides).
   - Deploy: health check path, restart policy (never / on failure with max retries, default 10 / always), pre-deploy command.
   - Scale: replicas, CPU and memory limit per replica.
   - Volumes: a mount path and size; a service with a volume has one replica and is pinned to one node.
   - Danger: delete service.
3. **Changes are staged.** Saving a setting stages it, and a banner offers "Deploy N changes". Settings that affect the build (source, root directory, build command, builder) trigger a build; the rest redeploy the current image. *(designer's call)*
4. **A deployment is an immutable record:** the commit, the image digest, a snapshot of the service's settings, and its variables' values, encrypted. Rolling back redeploys that deployment's image, settings and variable values, makes them the service's current settings, and turns auto-deploy off for the service so the next push can't undo it; the service page says so. *(designer's call)* Statuses: queued, building, deploying, active, failed, crashed, removed, cancelled.
5. **Variables are encrypted at rest** with the existing vault (`MERIDIAN_SECRETS_KEY`) and are visible to signed-in users on click, as on Railway. They are never logged and never in events. This relaxes README principle 4 (secrets write-only). *(designer's call)*
6. **Meridian sets** `PORT`, `MERIDIAN_SERVICE_NAME`, `MERIDIAN_PROJECT_NAME`, `MERIDIAN_PRIVATE_DOMAIN` and `MERIDIAN_PUBLIC_DOMAIN` on every service, like Railway's `RAILWAY_*`.

### Install and servers

7. **One installer script, three roles.** `install.sh --role control|builder|node [--join <token>]`, roles combinable (`--role control,builder`). It checks the OS (Ubuntu 22.04/24.04, Debian 12/13), detects LXC and explains exactly what to enable on the Proxmox host (nesting, `/dev/net/tun`), installs Docker from Docker's apt repo, and starts the role's containers as systemd-managed `docker run`s. It is idempotent, so re-running upgrades.
8. **The control plane install** always serves HTTPS: with a domain, a Let's Encrypt certificate; without one, a self-signed certificate whose fingerprint is part of every join line, so tokens and variables never cross the internet in clear. It generates `SECRET_KEY_BASE` and `MERIDIAN_SECRETS_KEY` into `/etc/meridian/meridian.env` (root-only), starts Meridian behind Torii, and prints the URL and the first-run setup code. With no domain it uses `http://<ip>`; the setup wizard asks for one and turns on HTTPS.
9. **Joining.** Settings → Servers → Add server → pick a role → a single-use join token (expires in 1 h) in a copy-paste line. The joining server exchanges it for a per-server token, reusing today's claimed agent tokens. A node runs the existing `meridian-agent` (snapshots, logs, stats) and `kaji node`; a builder runs `meridian-agent` and `kaji build`. *(designer's call: keep the two agents separate; merging them is later.)*
10. **What goes away:** phase 2's SSH build runner, `buildkey`, server SSH fields, `build_on_push`/`deploy_on_push` and the version-file commit, `hosts: ["*"]` and the per-node `cloudflared` accessory logic; and projects' infra repo fields (`repo_full_name`, `config_globs`, `direct_commits`, sync), `deploy_mode` and `ci` mode, version files, releases from Git, PR-based New app, the CI workflow and its docs, `kaji deploy` over SSH, `kaji/internal/remote`, `kamalimport`, `appconfigs` and the YAML `Files` in the node contract. Board, map, servers, live logs and stats, traffic and activity stay. A fresh migration set replaces 0001–0003, since installs start fresh. Phase 2 pieces that fit carry over: the build queue (newest commit wins), cancel and rebuild, the 1 MiB log cap, server roles, and `global_secrets` as the home of the GitHub App's credentials. `[skip ci]` in a commit message skips its build. *(designer's call)*

### GitHub

11. **The GitHub App is created from the UI** with GitHub's app-manifest flow (one click, then "Install" on the repos you choose). Its ID, key and webhook secret are stored encrypted in the database, not in env vars. *(designer's call)*
12. **Pushes arrive by webhook** when GitHub can reach Meridian; Meridian also polls each auto-deploy service's branch head every 60 s as a fallback, so a control plane on a private network still works. A newer commit replaces a queued build of the same service.

### Builds

13. **`kaji build` on the builder polls the control plane for jobs**, like `kaji node`. One build at a time per builder in this version.
14. **Source never needs a GitHub token on the builder.** The builder fetches the commit's tarball from the control plane, which streams it from GitHub with the installation token. The builder strips GitHub's top directory and builds from the service's root directory.
15. **How it builds.** `Dockerfile` in the root directory → BuildKit Dockerfile front end. Otherwise Railpack (as a Go library) produces the plan and BuildKit builds it; custom build and start commands are passed to Railpack. With a Dockerfile, a custom start command overrides the image's command at run time. BuildKit keeps its cache on the builder's disk.
16. **The registry runs on the builder**, bound to the builder's mesh address only, plain HTTP over the encrypted mesh. The installer adds it to each node's Docker `insecure-registries`. Images are `<builder-mesh-ip>:5000/<project>/<service>:<deployment id>` and nodes pull by digest. Old images are garbage-collected, keeping the last 10 deployments per service. *(designer's call)*
17. **Build logs stream** from the builder to the control plane and to the browser live; each deployment keeps its last 1 MiB of build log. A build can be cancelled.

### Running services

18. **The node contract becomes structured.** `nodeapi.Unit` carries a service replica's resolved spec (image digest, command, env, port, health check, restart policy, CPU and memory limits, volumes, private DNS names, routes) instead of Kaji YAML. `kaji node` keeps its loop, fingerprints, reports and Torii health switch, and drops `appconfig`.
19. **Placement.** The control plane places replicas on nodes with the most free memory (from agent snapshots), spreading a service's replicas across different nodes where it can. A service with a volume, and every database, is placed once and pinned. If a node is gone for 5 minutes, stateless replicas on it are placed elsewhere; pinned ones wait and the UI says so. *(designer's call)*
20. **Restart policy and limits are Docker's** (`--restart`, `--cpus`, `--memory`).
21. **Pre-deploy command** runs once, in a one-off container from the new image on one node, with the service's variables. Non-zero exit fails the deployment and nothing switches.
22. **Zero-downtime switch.** As today: start the new container, wait for the health check path (or the port to accept connections when none is set), switch Torii, stop the old one.

### Networking

23. **WireGuard mesh, managed by Meridian, from milestone 1** (the registry and node-to-builder traffic depend on it). Every server (control plane, builder, nodes) gets a mesh address from `10.210.0.0/16`, and each node gets a container subnet `10.211.<n>.0/24` for its Docker network. Keys are made on the server; public keys and endpoints go through the control plane in desired state. Full mesh, UDP 51820 between servers. `kaji node` and `kaji build` use kernel WireGuard when present and embedded userspace `wireguard-go` otherwise (LXC).
24. **Private DNS.** `kaji node` answers `<service>.<project>.internal` with the container addresses (`10.211.<n>.x`) of that service's replicas, routed over WireGuard, so two replicas or two databases on one node never clash on ports. Torii proxies to the same addresses, and database URLs use the private name. It serves as Docker's embedded DNS's upstream for the node's network. Everything else forwards to the host's resolver. Projects are not isolated from each other on the mesh in this version.
25. **Public traffic: Torii on every node.** Every node's Torii knows every route and proxies over the mesh to a healthy replica wherever it runs, so DNS can point at any or all nodes.
26. **Domains.** In Settings the operator sets a wildcard base domain (`*.apps.example.com` pointed at their nodes); a generated domain is `<service>-<project>.apps.example.com`. Without one, generated domains use `sslip.io` on a node's public IP. Custom domains are added per service, and the UI shows the DNS record to create and whether it resolves.
27. **Certificates are issued centrally.** The control plane runs ACME (Let's Encrypt, HTTP-01). Every Torii forwards `/.well-known/acme-challenge/` to the control plane over the mesh, and certificates reach nodes in desired state, encrypted like secrets. *(designer's call)*
28. **Cloudflare Tunnel is optional**, a setting that runs `cloudflared` on every node pointed at the local Torii.

### Databases

29. **Templates for Postgres and Redis.** A database service is an image service with a volume, a generated password and published variables (`DATABASE_URL`, `PGHOST`, … / `REDIS_URL`) that use the private domain. It is pinned to one node. Its settings page shows connection details and a copy button.

## Milestones

Each gets its own plan.

1. **End to end, across servers.** WireGuard mesh, fresh schema, installer (all three roles), join flow, GitHub App from the UI, repo and image services, `kaji build` with Dockerfile and Railpack, registry, structured node contract, generated domain with `sslip.io` or a wildcard base domain, variables, deployments with logs and rollback, staged changes. Removes the Git-driven code.
2. **Many nodes.** Private DNS, placement and replicas, Torii proxying across nodes, central ACME and custom domains, resource limits, restart policy, health checks.
3. **Databases.** Postgres and Redis templates, volumes, variable references, pre-deploy command, optional Cloudflare Tunnel.

## What's left to the builder

- The new schema and its migrations.
- The installer's exact steps per OS and how it supervises containers.
- The `nodeapi` structs, and the build job protocol between `kaji build` and the control plane.
- How Railpack is embedded (library vs its CLI in the `kaji build` image) and how BuildKit runs (sidecar `buildkitd` container).
- The UI's layout, following the app page's existing sections and Railway's settings order.
- Placement's tie-breaking and how often it re-checks.

## Known limits

- No database backups yet.
- One builder: builds queue, and if it is down nothing builds (running services are unaffected).
- One control plane: if it is down, services keep running and serving, but nothing deploys and certificates don't renew.
- Builds use the builder's CPU architecture; nodes of another architecture can't run them.
- Nodes need to reach each other on UDP 51820; nodes behind NAT without a port forward can't join the mesh yet.
- All projects can reach each other over the private network.
